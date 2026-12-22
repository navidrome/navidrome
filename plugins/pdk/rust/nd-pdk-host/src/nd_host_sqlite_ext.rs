// Row-by-row reading of a QueryRows result. The wire format is described in the SQLite
// section of plugins/README.md.

use std::io::{self, BufReader, Read};

use extism_pdk::Error;
use nd_pdk_types::stream::Stream;

/// A value of a QueryRows row.
#[derive(Debug, Clone, PartialEq)]
pub enum Value {
    Null,
    Integer(i64),
    Real(f64),
    Text(String),
    Blob(Vec<u8>),
    Bool(bool),
}

/// The rows of a QueryRows result, read one at a time. Dropping it closes the cursor.
pub struct Rows {
    columns: Vec<String>,
    reader: Option<BufReader<Stream>>,
    done: bool,
}

/// Runs a query through `query_rows` and returns its rows. Each open `Rows` holds one of the
/// plugin's 2 cursor slots and a database connection, so drop or close it when done.
pub fn open_rows(query: &str, args: Vec<serde_json::Value>) -> Result<Rows, Error> {
    let (columns, stream) = crate::sqlite::query_rows(query, args)?;
    let stream = stream.ok_or_else(|| Error::msg("QueryRows returned no stream"))?;
    Ok(Rows {
        columns,
        reader: Some(BufReader::with_capacity(64 * 1024, stream)),
        done: false,
    })
}

impl Rows {
    pub fn columns(&self) -> &[String] {
        &self.columns
    }

    /// Closes the cursor, reporting an error that dropping it would ignore.
    pub fn close(mut self) -> Result<(), Error> {
        match self.reader.take() {
            Some(reader) => Ok(reader.into_inner().close()?),
            None => Ok(()),
        }
    }
}

impl Iterator for Rows {
    type Item = Result<Vec<Value>, Error>;

    fn next(&mut self) -> Option<Self::Item> {
        if self.done {
            return None;
        }
        let reader = self.reader.as_mut()?;
        match read_row(reader, self.columns.len()) {
            Ok(Some(row)) => Some(Ok(row)),
            Ok(None) => {
                self.done = true;
                None
            }
            Err(err) => {
                self.done = true;
                Some(Err(err.into()))
            }
        }
    }
}

impl Drop for Rows {
    fn drop(&mut self) {
        if let Some(reader) = self.reader.take() {
            let _ = reader.into_inner().close();
        }
    }
}

/// Reads one row, or None when the input ends before it starts.
fn read_row<R: Read>(r: &mut R, columns: usize) -> io::Result<Option<Vec<Value>>> {
    let mut row = Vec::with_capacity(columns);
    for i in 0..columns {
        match read_value(r)? {
            Some(value) => row.push(value),
            None if i == 0 => return Ok(None),
            None => return Err(io::ErrorKind::UnexpectedEof.into()),
        }
    }
    Ok((columns > 0).then_some(row))
}

fn read_value<R: Read>(r: &mut R) -> io::Result<Option<Value>> {
    let mut tag = [0u8; 1];
    if r.read(&mut tag)? == 0 {
        return Ok(None);
    }
    let value = match tag[0] {
        0 => Value::Null,
        1 => Value::Integer(i64::from_le_bytes(read_array(r)?)),
        2 => Value::Real(f64::from_le_bytes(read_array(r)?)),
        3 => Value::Text(
            String::from_utf8(read_bytes(r)?)
                .map_err(|err| io::Error::new(io::ErrorKind::InvalidData, err))?,
        ),
        4 => Value::Blob(read_bytes(r)?),
        5 => Value::Bool(read_array::<_, 1>(r)?[0] != 0),
        t => {
            return Err(io::Error::new(
                io::ErrorKind::InvalidData,
                format!("unknown value type {t}"),
            ))
        }
    };
    Ok(Some(value))
}

fn read_array<R: Read, const N: usize>(r: &mut R) -> io::Result<[u8; N]> {
    let mut buf = [0u8; N];
    r.read_exact(&mut buf)?;
    Ok(buf)
}

fn read_bytes<R: Read>(r: &mut R) -> io::Result<Vec<u8>> {
    let len = u32::from_le_bytes(read_array(r)?) as usize;
    let mut buf = vec![0u8; len];
    r.read_exact(&mut buf)?;
    Ok(buf)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rows(mut input: &[u8], columns: usize) -> io::Result<Vec<Vec<Value>>> {
        let mut out = Vec::new();
        while let Some(row) = read_row(&mut input, columns)? {
            out.push(row);
        }
        Ok(out)
    }

    #[test]
    fn decodes_every_type() {
        let input = [
            &[1, 1, 0, 0, 0, 0, 0, 0, 0][..],
            &[2, 0, 0, 0, 0, 0, 0, 4, 0x40],
            &[3, 3, 0, 0, 0, b'h', 0xc3, 0xa9],
            &[0],
            &[4, 2, 0, 0, 0, 1, 2],
            &[5, 1],
            &[5, 0],
        ]
        .concat();

        assert_eq!(
            rows(&input, 7).unwrap(),
            vec![vec![
                Value::Integer(1),
                Value::Real(2.5),
                Value::Text("hé".into()),
                Value::Null,
                Value::Blob(vec![1, 2]),
                Value::Bool(true),
                Value::Bool(false),
            ]]
        );
    }

    #[test]
    fn reads_rows_in_order() {
        let input = [
            &[1, 7, 0, 0, 0, 0, 0, 0, 0][..],
            &[1, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff],
        ]
        .concat();

        assert_eq!(
            rows(&input, 1).unwrap(),
            vec![vec![Value::Integer(7)], vec![Value::Integer(-1)]]
        );
    }

    #[test]
    fn empty_result_has_no_rows() {
        assert!(rows(&[], 2).unwrap().is_empty());
    }

    #[test]
    fn truncated_input_is_an_error() {
        for input in [
            &[1, 7, 0, 0][..],
            &[3, 5, 0],
            &[3, 5, 0, 0, 0, b'a', b'b'],
            &[1, 7, 0, 0, 0, 0, 0, 0, 0],
            &[5],
        ] {
            let err = rows(input, 2).unwrap_err();
            assert_eq!(err.kind(), io::ErrorKind::UnexpectedEof, "input {input:?}");
        }
    }

    #[test]
    fn unknown_type_is_an_error() {
        let err = rows(&[9], 1).unwrap_err();
        assert_eq!(err.kind(), io::ErrorKind::InvalidData);
    }
}

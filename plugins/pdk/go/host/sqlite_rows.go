package host

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// Type bytes of the SQLiteQueryRows stream.
const (
	sqliteNull byte = iota
	sqliteInteger
	sqliteReal
	sqliteText
	sqliteBlob
	sqliteBool
)

// SQLiteRows reads a QueryRows result one row at a time, like database/sql's Rows.
// Values are int64, float64, string, []byte, bool or nil.
type SQLiteRows struct {
	columns []string
	stream  io.ReadCloser
	r       *bufio.Reader
	values  []any
	err     error
	done    bool
}

// SQLiteOpenRows runs a query through SQLiteQueryRows and returns its rows. Close them when done: an open
// cursor holds one of the plugin's 2 cursor slots and a database connection.
func SQLiteOpenRows(query string, args []any) (*SQLiteRows, error) {
	columns, stream, err := SQLiteQueryRows(query, args)
	if err != nil {
		return nil, err
	}
	return &SQLiteRows{columns: columns, stream: stream, r: bufio.NewReaderSize(stream, 64*1024)}, nil
}

func (rs *SQLiteRows) Columns() []string { return rs.columns }

// Next reads the next row. It returns false at the end of the rows or on an error, which Err reports.
func (rs *SQLiteRows) Next() bool {
	rs.values = nil
	if rs.done || len(rs.columns) == 0 {
		return false
	}
	values := make([]any, len(rs.columns))
	for i := range values {
		v, err := readSQLiteValue(rs.r)
		if err != nil {
			rs.done = true
			if i > 0 && errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			if !errors.Is(err, io.EOF) {
				rs.err = err
			}
			return false
		}
		values[i] = v
	}
	rs.values = values
	return true
}

// Values returns the current row, or nil when Next has not returned one.
func (rs *SQLiteRows) Values() []any { return rs.values }

// Scan copies the current row into dest, which takes *int64, *int, *float64, *string, *[]byte, *bool or *any.
// Only *any accepts NULL.
func (rs *SQLiteRows) Scan(dest ...any) error {
	if rs.values == nil {
		return errors.New("sqlite: Scan called without a row from Next")
	}
	if len(dest) != len(rs.values) {
		return fmt.Errorf("sqlite: expected %d destination arguments in Scan, not %d", len(rs.values), len(dest))
	}
	for i, d := range dest {
		if err := scanSQLiteValue(d, rs.values[i]); err != nil {
			return fmt.Errorf("sqlite: column %d (%s): %w", i, rs.columns[i], err)
		}
	}
	return nil
}

func (rs *SQLiteRows) Err() error { return rs.err }

// Close closes the cursor. Calling it more than once is safe.
func (rs *SQLiteRows) Close() error {
	rs.values = nil
	if rs.stream == nil {
		return nil
	}
	rs.done = true
	err := rs.stream.Close()
	rs.stream = nil
	return err
}

// readSQLiteValue returns io.EOF only when the stream ends before the value's type byte.
func readSQLiteValue(r *bufio.Reader) (any, error) {
	typ, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	var v any
	switch typ {
	case sqliteNull:
		return nil, nil
	case sqliteInteger:
		var n uint64
		n, err = readSQLiteUint64(r)
		v = int64(n)
	case sqliteReal:
		var n uint64
		n, err = readSQLiteUint64(r)
		v = math.Float64frombits(n)
	case sqliteText:
		var b []byte
		b, err = readSQLiteBytes(r)
		v = string(b)
	case sqliteBlob:
		v, err = readSQLiteBytes(r)
	case sqliteBool:
		var b byte
		b, err = r.ReadByte()
		v = b != 0
	default:
		return nil, fmt.Errorf("sqlite: unknown value type %d", typ)
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return v, err
}

func readSQLiteUint64(r io.Reader) (uint64, error) {
	var b [8]byte
	_, err := io.ReadFull(r, b[:])
	return binary.LittleEndian.Uint64(b[:]), err
}

func readSQLiteBytes(r io.Reader) ([]byte, error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.LittleEndian.Uint32(n[:]))
	_, err := io.ReadFull(r, b)
	return b, err
}

func scanSQLiteValue(dest, v any) error {
	if d, ok := dest.(*any); ok {
		*d = v
		return nil
	}
	if v == nil {
		return fmt.Errorf("converting NULL to %T is unsupported", dest)
	}
	switch d := dest.(type) {
	case *int64:
		if n, ok := v.(int64); ok {
			*d = n
			return nil
		}
	case *int:
		if n, ok := v.(int64); ok && int64(int(n)) == n {
			*d = int(n)
			return nil
		}
	case *float64:
		switch n := v.(type) {
		case float64:
			*d = n
			return nil
		case int64:
			*d = float64(n)
			return nil
		}
	case *string:
		switch s := v.(type) {
		case string:
			*d = s
			return nil
		case []byte:
			*d = string(s)
			return nil
		}
	case *[]byte:
		switch s := v.(type) {
		case []byte:
			*d = s
			return nil
		case string:
			*d = []byte(s)
			return nil
		}
	case *bool:
		switch b := v.(type) {
		case bool:
			*d = b
			return nil
		case int64:
			if b == 0 || b == 1 {
				*d = b == 1
				return nil
			}
		}
	}
	return fmt.Errorf("cannot scan %T into %T", v, dest)
}

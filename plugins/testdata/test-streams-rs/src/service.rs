//! Exports that call the generated StreamTest host functions.

use extism_pdk::*;
use serde::{Deserialize, Serialize};
use nd_pdk_types::stream::{self, Stream};
use std::io::{Read, Write};

use crate::streamtest;

#[derive(Deserialize)]
struct Input {
    #[serde(default)]
    text: String,
}

#[derive(Serialize, Default)]
struct Output {
    data: String,
    size: i64,
    error: String,
}

fn read_string(stream: Option<nd_pdk_types::stream::Stream>) -> Result<String, Error> {
    let mut stream = stream.ok_or_else(|| Error::msg("no stream"))?;
    let mut data = String::new();
    stream.read_to_string(&mut data)?;
    Ok(data)
}

#[plugin_fn]
pub fn open_read(Json(input): Json<Input>) -> FnResult<Json<Output>> {
    let mut out = Output::default();
    match streamtest::open(&input.text).and_then(read_string) {
        Ok(data) => out.data = data,
        Err(e) => out.error = e.to_string(),
    }
    Ok(Json(out))
}

// Each call returns a 64 KiB string, so a leaked response block per call runs past the memory cap.
#[plugin_fn]
pub fn echo_loop(Json(_input): Json<Input>) -> FnResult<Json<Output>> {
    let text = "x".repeat(64 * 1024);
    let mut out = Output::default();
    for i in 0..500 {
        match streamtest::echo(&text) {
            Ok(echoed) if echoed.len() == text.len() => out.size = i + 1,
            Ok(_) => {
                out.error = "short echo".to_string();
                break;
            }
            Err(e) => {
                out.error = e.to_string();
                break;
            }
        }
    }
    Ok(Json(out))
}

#[plugin_fn]
pub fn wrap(Json(input): Json<Input>) -> FnResult<Json<Output>> {
    let mut out = Output::default();
    let result = streamtest::open(&input.text).and_then(|body| {
        streamtest::wrap(streamtest::WrapRequest { prefix: "p:".to_string(), body })
    });
    match result {
        Ok(Some(resp)) => {
            out.size = resp.size;
            match read_string(resp.body) {
                Ok(data) => out.data = data,
                Err(e) => out.error = e.to_string(),
            }
        }
        Ok(None) => out.error = "no response".to_string(),
        Err(e) => out.error = e.to_string(),
    }
    Ok(Json(out))
}

fn new_buffer(text: &str) -> std::io::Result<Stream> {
    let mut buf = Stream::new_buffer()?;
    buf.write_all(text.as_bytes())?;
    Ok(buf)
}

// Writes and reads back a buffer twice, so the second read follows an end of stream.
#[plugin_fn]
pub fn buffer_roundtrip(Json(input): Json<Input>) -> FnResult<Json<Output>> {
    let mut out = Output::default();
    let result = Stream::new_buffer().and_then(|mut buf| {
        let mut parts = Vec::new();
        for _ in 0..2 {
            buf.write_all(input.text.as_bytes())?;
            let mut data = String::new();
            buf.read_to_string(&mut data)?;
            parts.push(data);
        }
        buf.close()?;
        Ok(parts.join("|"))
    });
    match result {
        Ok(data) => out.data = data,
        Err(e) => out.error = e.to_string(),
    }
    Ok(Json(out))
}

#[plugin_fn]
pub fn buffer_drain(Json(input): Json<Input>) -> FnResult<Json<Output>> {
    let mut out = Output::default();
    let result = new_buffer(&input.text)
        .map_err(Error::from)
        .and_then(|buf| streamtest::drain(Some(buf)));
    match result {
        Ok(data) => out.data = data,
        Err(e) => out.error = e.to_string(),
    }
    Ok(Json(out))
}

#[plugin_fn]
pub fn buffer_copy_self(Json(input): Json<Input>) -> FnResult<Json<Output>> {
    let mut out = Output::default();
    match new_buffer(&input.text).and_then(|buf| stream::copy(&buf, &buf)) {
        Ok(n) => out.size = n as i64,
        Err(e) => out.error = e.to_string(),
    }
    Ok(Json(out))
}

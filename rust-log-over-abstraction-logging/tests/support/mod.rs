//! The scripted runtime of the facade logging crate's tests
//! (rust-logging/tests/common) and the records its sink received, decoded with
//! the generated codec.
#![allow(dead_code)]
#[path = "../../../rust-logging/tests/common/mod.rs"]
mod common;
pub use common::*;
use abstraction_facade_logging::logging::{JsonRecord, Record};

/// The records the runtime's sink received, in order.
pub fn records(runtime: &Runtime) -> Vec<Record> {
    copied(&runtime.writes)
        .iter()
        .map(|frame| {
            let at = frame.find("\"record\":").unwrap_or_else(|| panic!("a record argument in {frame}")) + "\"record\":".len();
            Record::from_json(&frame.as_bytes()[at..frame.len() - 2]).unwrap_or_else(|e| panic!("a generated Record in {frame}: {e:?}"))
        })
        .collect()
}

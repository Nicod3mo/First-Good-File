//! The JavaScript boundary: three functions, JSON text in and out.
//!
//! None of them panics. Failures come back as
//! `{"ok":false,"error":{"code":"…","message":"…"}}`.

// wasm-bindgen wraps each exported function in a generated `unsafe` shim.
#![allow(unsafe_code)]

use wasm_bindgen::prelude::wasm_bindgen;

use crate::api;

/// Reads the CSV header row and counts the data rows.
///
/// Returns `{"ok":true,"headers":[…],"rows":N,"suggested":{"sku":…,"cases":…,"units_per_case":…}}`
/// where each suggestion is a header name or `null`. Errors: `invalid_csv`,
/// `too_large`.
#[wasm_bindgen]
pub fn inspect(csv: &str) -> String {
    api::inspect(csv)
}

/// Judges every data row of `csv` with `recipe` (a
/// `first-good-file.recipe.v1` JSON document) and `edits`
/// (`{"<row>":{"sku"|"cases"|"units_per_case":"text"}}`, or `""`/`"{}"`).
///
/// Returns `{"ok":true,"headers":[…],"bindings":{…},"rows":[{"row":2,
/// "disposition":"accepted"|"rejected","original":{…},"normalized":{…},
/// "reasons":[…]},…],"accepted":N,"rejected":N,"total_units":N|null,
/// "total_units_overflow":false,"order":"rejected_first"|"rejected_last"|"file",
/// "edited":[…]}`. Errors: `invalid_csv`, `invalid_recipe`, `unknown_header`,
/// `too_large`, `invalid_edits`.
#[wasm_bindgen]
pub fn process(csv: &str, recipe: &str, edits: &str) -> String {
    api::process(csv, recipe, edits)
}

/// Renders the accepted (`which` = `"accepted"`) or rejected
/// (`"rejected"`) rows as CSV text.
///
/// Returns `{"ok":true,"filename":"accepted.csv"|"rejected.csv","csv":"…"}`.
/// Errors: those of `process`, plus `invalid_request` for any other `which`.
#[wasm_bindgen]
pub fn export_csv(csv: &str, recipe: &str, edits: &str, which: &str) -> String {
    api::export_csv(csv, recipe, edits, which)
}

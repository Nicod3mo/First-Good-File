//! Helpers shared by the integration tests.
#![allow(dead_code)]

use serde_json::{Value, json};

/// Byte-identical copy of `demo/stock.csv` (the engine builds on its own in Docker).
pub const STOCK_CSV: &str = include_str!("../data/stock.csv");
/// Copy of `demo/recipe.json`.
pub const DEMO_RECIPE: &str = include_str!("../data/recipe.json");

/// Headers used by the small hand-made tables in these tests.
pub const BINDINGS: [&str; 3] = ["SKU", "Cases", "Pack"];

pub const KNOWN_CODES: [&str; 7] = [
    "invalid_csv",
    "invalid_recipe",
    "unknown_header",
    "too_large",
    "invalid_edits",
    "invalid_request",
    "internal",
];

pub fn parse(text: &str) -> Value {
    serde_json::from_str(text)
        .unwrap_or_else(|error| panic!("engine output is not JSON ({error}): {text}"))
}

pub fn inspect(csv: &str) -> Value {
    parse(&first_good_file_engine::inspect(csv))
}

pub fn process(csv: &str, recipe: &str, edits: &str) -> Value {
    parse(&first_good_file_engine::process(csv, recipe, edits))
}

pub fn export(csv: &str, recipe: &str, edits: &str, which: &str) -> Value {
    parse(&first_good_file_engine::export_csv(
        csv, recipe, edits, which,
    ))
}

/// Runs `process` and asserts it succeeded.
pub fn processed(csv: &str, recipe: &str, edits: &str) -> Value {
    let result = process(csv, recipe, edits);
    assert_eq!(result["ok"], true, "expected success, got {result}");
    result
}

/// The CSV text of a successful export.
pub fn exported(csv: &str, recipe: &str, edits: &str, which: &str) -> String {
    let result = export(csv, recipe, edits, which);
    assert_eq!(result["ok"], true, "expected success, got {result}");
    result["csv"].as_str().expect("csv is text").to_owned()
}

/// Asserts `result` is an error envelope of exactly `{ok, error: {code, message}}`
/// and returns the code and message.
pub fn failure(result: &Value) -> (String, String) {
    assert_eq!(result["ok"], false, "expected an error, got {result}");
    let envelope = result.as_object().expect("envelope is an object");
    assert_eq!(envelope.len(), 2, "unexpected envelope fields: {result}");
    let error = result["error"].as_object().expect("error is an object");
    assert_eq!(error.len(), 2, "unexpected error fields: {result}");
    let code = result["error"]["code"].as_str().expect("code").to_owned();
    let message = result["error"]["message"]
        .as_str()
        .expect("message")
        .to_owned();
    assert!(KNOWN_CODES.contains(&code.as_str()), "unknown code {code}");
    assert!(!message.is_empty());
    (code, message)
}

/// Asserts the call failed with `code` and a message containing `fragment`.
pub fn assert_error(result: &Value, code: &str, fragment: &str) {
    let (actual_code, message) = failure(result);
    assert_eq!(actual_code, code, "message: {message}");
    assert!(
        message.contains(fragment),
        "message {message:?} does not contain {fragment:?}"
    );
}

pub fn row(result: &Value, number: u64) -> &Value {
    result["rows"]
        .as_array()
        .expect("rows")
        .iter()
        .find(|row| row["row"] == number)
        .unwrap_or_else(|| panic!("row {number} missing from {result}"))
}

/// Row numbers in display order.
pub fn row_numbers(result: &Value) -> Vec<u64> {
    result["rows"]
        .as_array()
        .expect("rows")
        .iter()
        .map(|row| row["row"].as_u64().expect("row number"))
        .collect()
}

pub fn reasons(result: &Value, number: u64) -> Vec<String> {
    row(result, number)["reasons"]
        .as_array()
        .expect("reasons")
        .iter()
        .map(|reason| reason.as_str().expect("reason text").to_owned())
        .collect()
}

pub fn disposition(result: &Value, number: u64) -> String {
    row(result, number)["disposition"]
        .as_str()
        .expect("disposition")
        .to_owned()
}

pub fn normalized_sku(result: &Value, number: u64) -> String {
    row(result, number)["normalized"]["sku"]
        .as_str()
        .expect("normalized sku")
        .to_owned()
}

/// A `first-good-file.recipe.v1` document with no instruction lines.
pub fn recipe(bindings: [&str; 3], steps: Value) -> String {
    json!({
        "version": "first-good-file.recipe.v1",
        "bindings": { "sku": bindings[0], "cases": bindings[1], "units_per_case": bindings[2] },
        "instructions": [],
        "steps": steps,
    })
    .to_string()
}

pub fn strip(prefix: &str) -> Value {
    json!({ "op": "strip_prefix", "field": "sku", "prefix": prefix })
}

pub fn multiply() -> Value {
    json!({ "op": "multiply", "left": "cases", "right": "units_per_case", "into": "units" })
}

pub fn dedupe() -> Value {
    json!({ "op": "reject_duplicates", "field": "sku" })
}

pub fn order(rejected: &str) -> Value {
    json!({ "op": "order", "rejected": rejected })
}

/// The demo's four steps.
pub fn demo_steps() -> Value {
    json!([strip("SKU-"), multiply(), dedupe(), order("first")])
}

/// A CSV with the given headers and rows, written by the csv crate so cells
/// holding commas, quotes or line breaks are quoted correctly.
pub fn csv_text(headers: &[&str], rows: &[Vec<&str>]) -> String {
    let mut writer = csv::WriterBuilder::new()
        .terminator(csv::Terminator::Any(b'\n'))
        .from_writer(Vec::new());
    writer.write_record(headers).expect("header row");
    for row in rows {
        writer.write_record(row).expect("data row");
    }
    String::from_utf8(writer.into_inner().expect("flush")).expect("utf-8")
}

/// A `SKU,Cases,Pack` table.
pub fn table(rows: &[[&str; 3]]) -> String {
    let rows: Vec<Vec<&str>> = rows.iter().map(|row| row.to_vec()).collect();
    csv_text(&BINDINGS, &rows)
}

/// Parses CSV text (with a header row) into its data records.
pub fn records(text: &str) -> Vec<Vec<String>> {
    csv::Reader::from_reader(text.as_bytes())
        .records()
        .map(|record| {
            record
                .expect("export is valid CSV")
                .iter()
                .map(str::to_owned)
                .collect()
        })
        .collect()
}

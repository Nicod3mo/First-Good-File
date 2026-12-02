//! Limits: CSV ≤ 5 MiB, ≤ 50,000 data rows, ≤ 256 columns, cells ≤ 1,000
//! characters; recipe ≤ 64 KiB with 1–16 steps and ≤ 16 instructions of
//! ≤ 200 characters; edits bounded like cells.

mod common;

use common::*;
use first_good_file_engine::limits::{
    MAX_CELL_CHARS, MAX_COLUMNS, MAX_CSV_BYTES, MAX_DATA_ROWS, MAX_EDITS_BYTES, MAX_INSTRUCTIONS,
    MAX_RECIPE_BYTES, MAX_STEPS,
};
use serde_json::{Value, json};

const DEMO_BINDINGS: [&str; 3] = ["Item Code", "Cases", "Pack Size"];

/// A `SKU,Cases,Pack` CSV of exactly `total` bytes with distinct SKUs of up
/// to MAX_CELL_CHARS characters.
fn csv_of_size(total: usize) -> String {
    const HEADER: &str = "SKU,Cases,Pack\n";
    const TAIL: &str = ",1,1\n";
    let body = total - HEADER.len();
    let rows = body.div_ceil(MAX_CELL_CHARS + TAIL.len());
    let chars = body - rows * TAIL.len();
    let (base, extra) = (chars / rows, chars % rows);
    let mut csv = String::with_capacity(total);
    csv.push_str(HEADER);
    for index in 0..rows {
        let width = base + usize::from(index < extra);
        csv.push_str(&format!("{index:0>width$}"));
        csv.push_str(TAIL);
    }
    assert_eq!(csv.len(), total);
    csv
}

fn numbered_rows(count: usize, sku: impl Fn(usize) -> String) -> String {
    let mut csv = String::from("SKU,Cases,Pack\n");
    for index in 0..count {
        csv.push_str(&sku(index));
        csv.push_str(",1,2\n");
    }
    csv
}

#[test]
fn a_csv_of_exactly_5_mib_is_read_and_one_byte_more_is_too_large() {
    let steps = recipe(BINDINGS, json!([multiply()]));
    let at_limit = csv_of_size(MAX_CSV_BYTES);
    let rows = inspect(&at_limit)["rows"].as_u64().expect("rows");
    let result = processed(&at_limit, &steps, "");
    assert_eq!(result["accepted"], rows);
    assert_eq!(result["total_units"], rows);

    let over = csv_of_size(MAX_CSV_BYTES + 1);
    let message = "the CSV is 5242881 bytes; the limit is 5242880 bytes (5 MiB)";
    assert_error(&inspect(&over), "too_large", message);
    assert_error(&process(&over, &steps, ""), "too_large", message);
    assert_error(&export(&over, &steps, "", "rejected"), "too_large", message);
}

#[test]
fn fifty_thousand_data_rows_are_fine_and_one_more_is_too_large() {
    let steps = recipe(BINDINGS, json!([multiply(), dedupe(), order("first")]));
    let result = processed(
        &numbered_rows(MAX_DATA_ROWS, |i| format!("S{i}")),
        &steps,
        "",
    );
    assert_eq!(result["accepted"], 50_000);
    assert_eq!(result["total_units"], 100_000);
    assert_eq!(row_numbers(&result).last(), Some(&50_001));

    let over = numbered_rows(MAX_DATA_ROWS + 1, |i| format!("S{i}"));
    assert_error(
        &inspect(&over),
        "too_large",
        "the CSV has more than 50000 data rows",
    );
    assert_error(
        &process(&over, &steps, ""),
        "too_large",
        "more than 50000 data rows",
    );
}

#[test]
fn a_duplicate_group_of_fifty_thousand_rows_keeps_each_reason_short() {
    let steps = recipe(BINDINGS, json!([dedupe()]));
    let result = processed(
        &numbered_rows(MAX_DATA_ROWS, |_| "Z".to_owned()),
        &steps,
        "",
    );
    assert_eq!(result["rejected"], 50_000);
    let reason = &reasons(&result, 50_001)[0];
    assert!(reason.ends_with(" and 49980 more)"), "{reason}");
    assert!(reason.len() < 200, "{reason}");
}

#[test]
fn columns_are_limited_to_256() {
    let headers = |count: usize| {
        (0..count)
            .map(|index| format!("h{index}"))
            .collect::<Vec<_>>()
            .join(",")
    };
    let at_limit = inspect(&format!("{}\n", headers(MAX_COLUMNS)));
    assert_eq!(at_limit["headers"].as_array().expect("headers").len(), 256);
    assert_error(
        &inspect(&format!("{}\n", headers(MAX_COLUMNS + 1))),
        "too_large",
        "the CSV has 257 columns; the limit is 256",
    );
}

#[test]
fn cells_are_limited_to_1000_characters_not_bytes() {
    let wide = "é".repeat(MAX_CELL_CHARS);
    let csv = format!("SKU,Cases,Pack\n{wide},1,1\n");
    let result = processed(&csv, &recipe(BINDINGS, json!([multiply()])), "");
    assert_eq!(normalized_sku(&result, 2), wide);

    let csv = format!(
        "SKU,Cases,Pack\nA,1,1\nB,{},1\n",
        "1".repeat(MAX_CELL_CHARS + 1)
    );
    assert_error(
        &inspect(&csv),
        "too_large",
        "row 3, column 2 has 1001 characters; the limit is 1000 per cell",
    );
    let csv = format!("{},Cases,Pack\n", "h".repeat(MAX_CELL_CHARS + 1));
    assert_error(
        &inspect(&csv),
        "too_large",
        "row 1, column 1 has 1001 characters",
    );
}

#[test]
fn recipes_are_limited_to_64_kib() {
    let at_limit = format!(
        "{DEMO_RECIPE}{}",
        " ".repeat(MAX_RECIPE_BYTES - DEMO_RECIPE.len())
    );
    assert_eq!(at_limit.len(), MAX_RECIPE_BYTES);
    assert_eq!(processed(STOCK_CSV, &at_limit, "")["total_units"], 32);
    assert_error(
        &process(STOCK_CSV, &format!("{at_limit} "), ""),
        "too_large",
        "the recipe is 65537 bytes; the limit is 65536 bytes",
    );
}

#[test]
fn recipes_hold_1_to_16_steps() {
    let mut steps: Vec<Value> = (0..14).map(|index| strip(&format!("P{index}-"))).collect();
    steps.push(multiply());
    steps.push(order("first"));
    assert_eq!(steps.len(), MAX_STEPS);
    let result = processed(STOCK_CSV, &recipe(DEMO_BINDINGS, json!(steps)), "");
    assert_eq!(result["accepted"], 5);
    assert_eq!(result["total_units"], 32 + 30 + 12);

    steps.insert(0, strip("X"));
    assert_error(
        &process(STOCK_CSV, &recipe(DEMO_BINDINGS, json!(steps)), ""),
        "invalid_recipe",
        "a recipe needs 1 to 16 steps; this one has 17",
    );
    assert_error(
        &process(STOCK_CSV, &recipe(DEMO_BINDINGS, json!([])), ""),
        "invalid_recipe",
        "a recipe needs 1 to 16 steps; this one has 0",
    );
}

#[test]
fn instructions_are_limited_to_16_lines_of_200_characters() {
    let mut document: Value = serde_json::from_str(DEMO_RECIPE).expect("demo recipe");
    document["instructions"] = json!(vec!["x".repeat(200); MAX_INSTRUCTIONS]);
    assert_eq!(
        processed(STOCK_CSV, &document.to_string(), "")["total_units"],
        32
    );

    document["instructions"] = json!(vec!["x"; MAX_INSTRUCTIONS + 1]);
    assert_error(
        &process(STOCK_CSV, &document.to_string(), ""),
        "invalid_recipe",
        "a recipe can hold at most 16 instructions; this one has 17",
    );
    document["instructions"] = json!(["strip SKU- from SKU", "x".repeat(201)]);
    assert_error(
        &process(STOCK_CSV, &document.to_string(), ""),
        "invalid_recipe",
        "instruction 2 is longer than 200 characters",
    );
}

#[test]
fn prefixes_are_limited_to_32_characters() {
    for prefix in ["P".repeat(32), "é".repeat(32)] {
        let steps = recipe(DEMO_BINDINGS, json!([strip(&prefix)]));
        assert_eq!(processed(STOCK_CSV, &steps, "")["ok"], true);
    }
    let steps = recipe(DEMO_BINDINGS, json!([strip(&"P".repeat(33))]));
    assert_error(
        &process(STOCK_CSV, &steps, ""),
        "invalid_recipe",
        "step 1 (strip_prefix): prefix must be 1 to 32 characters",
    );
}

#[test]
fn edited_cells_are_limited_like_file_cells() {
    let at_limit = json!({ "2": { "sku": "é".repeat(MAX_CELL_CHARS) } }).to_string();
    let result = processed(STOCK_CSV, DEMO_RECIPE, &at_limit);
    assert_eq!(disposition(&result, 2), "accepted");

    let over = json!({ "2": { "cases": "1".repeat(MAX_CELL_CHARS + 1) } }).to_string();
    assert_error(
        &process(STOCK_CSV, DEMO_RECIPE, &over),
        "too_large",
        "the edit for row 2 cases has 1001 characters; the limit is 1000 per cell",
    );

    let huge = format!("{{}}{}", " ".repeat(MAX_EDITS_BYTES));
    assert_error(
        &process(STOCK_CSV, DEMO_RECIPE, &huge),
        "too_large",
        "the edits are 5242882 bytes; the limit is 5242880 bytes",
    );
}

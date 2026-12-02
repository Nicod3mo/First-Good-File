//! Malformed input: CSV shape, recipes, edits, and the order problems are
//! reported in.

mod common;

use common::*;
use serde_json::{Value, json};

const DEMO_HEADER: &str = "Item Code,Description,Cases,Pack Size,Warehouse\n";

#[test]
fn rows_with_the_wrong_number_of_cells_are_rejected_with_a_reason() {
    // One stray row (a footer, an unquoted comma) must not sink the file:
    // it is rejected and explained, and every other row is judged.
    let steps = recipe(["a", "b", "c"], json!([multiply()]));
    let csv = "a,b,c\n1,2,3\n4,5\n6,7,8,9\nTotal,42\n";
    assert_eq!(inspect(csv)["rows"], 4);
    let result = processed(csv, &steps, "");
    assert_eq!(disposition(&result, 2), "accepted");
    assert_eq!(
        reasons(&result, 3),
        [
            "the row has 2 cells but the header row has 3 cells",
            "units per case is missing"
        ]
    );
    assert_eq!(
        reasons(&result, 4),
        ["the row has 4 cells but the header row has 3 cells"]
    );
    assert_eq!(
        reasons(&result, 5),
        [
            "the row has 2 cells but the header row has 3 cells",
            "units per case is missing"
        ]
    );
    assert_eq!(result["accepted"], 1);
    assert_eq!(result["total_units"], 6);

    let demo_row = processed(
        &format!("{DEMO_HEADER}SKU-9,Oat milk, 1L,2,6,North\n"),
        DEMO_RECIPE,
        "",
    );
    assert_eq!(
        reasons(&demo_row, 2)[0],
        "the row has 6 cells but the header row has 5 cells"
    );
}

#[test]
fn an_edit_fixes_a_row_that_does_not_line_up() {
    // The edit form shows the row's three values; applying it means the
    // analyst has checked them, so the row is judged on its values alone.
    let steps = recipe(["a", "b", "c"], json!([multiply()]));
    let csv = "a,b,c\n1,2,3\n4,5\n6,7,8,9\n";
    let result = processed(csv, &steps, r#"{"3":{"units_per_case":"2"}}"#);
    assert_eq!(disposition(&result, 3), "accepted");
    assert_eq!(result["total_units"], 16);
    // Rows without an edit are still held to the header row.
    assert_eq!(
        reasons(&result, 4),
        ["the row has 4 cells but the header row has 3 cells"]
    );
    let checked = processed(csv, &steps, r#"{"4":{"sku":"6"}}"#);
    assert_eq!(disposition(&checked, 4), "accepted");
}

#[test]
fn extra_cells_that_are_blank_are_ignored() {
    let steps = recipe(["a", "b", "c"], json!([multiply()]));
    let result = processed("a,b,c\n1,2,3,\n4,5,6, ,\n", &steps, "");
    assert_eq!(result["accepted"], 2);
    assert_eq!(result["total_units"], 36);
}

#[test]
fn an_unterminated_quote_swallows_the_rest_of_the_file_and_is_reported() {
    let csv = "SKU,Cases,Pack\nSKU-1,2,6\n\"SKU-2,3,4\nSKU-3,1,1\n";
    assert_error(
        &inspect(csv),
        "invalid_csv",
        "row 3 opens a quoted cell that is never closed",
    );
    // A quote inside an unquoted cell is an ordinary character.
    let inches = "SKU,Cases,Pack\nTV 55\" screen,1,1\n";
    assert_eq!(inspect(inches)["rows"], 1);
}

#[test]
fn an_unterminated_quote_is_reported_even_when_the_swallowed_text_is_long() {
    // The open cell holds the rest of the file, far over the cell limit;
    // the stray quote is the cause, so that is what the error names.
    let mut csv = String::from("SKU,Cases,Pack\nA,1,1\n\r\n\"B,2,2\n");
    for index in 0..200 {
        csv.push_str(&format!("SKU-{index},1,1\n"));
    }
    assert_error(
        &inspect(&csv),
        "invalid_csv",
        "row 4 opens a quoted cell that is never closed",
    );
    assert_error(
        &inspect("SKU,\"Cases,Pack\nA,1,1\n"),
        "invalid_csv",
        "row 1 opens a quoted cell that is never closed",
    );
    // A closed quoted cell with line breaks keeps the later rows' numbers.
    assert_error(
        &inspect("SKU,Cases,Pack\n\"A\nB\",1,1\nC,\"2\n"),
        "invalid_csv",
        "row 3 opens a quoted cell that is never closed",
    );
}

#[test]
fn a_csv_without_a_header_row_is_invalid() {
    for text in ["", "\n", "\r\n\r\n", "\u{feff}"] {
        assert_error(&inspect(text), "invalid_csv", "the CSV is empty");
    }
}

#[test]
fn a_header_only_csv_has_no_rows_to_judge() {
    let result = processed(DEMO_HEADER, DEMO_RECIPE, "");
    assert_eq!(result["rows"], json!([]));
    assert_eq!(result["accepted"], 0);
    assert_eq!(result["rejected"], 0);
    assert_eq!(result["total_units"], 0);
    assert_eq!(inspect(DEMO_HEADER)["rows"], 0);
}

#[test]
fn a_byte_order_mark_and_other_line_endings_change_nothing() {
    let expected = first_good_file_engine::process(STOCK_CSV, DEMO_RECIPE, "");
    for variant in [
        format!("\u{feff}{}", STOCK_CSV.replace('\n', "\r\n")),
        STOCK_CSV.replace('\n', "\r"),
        STOCK_CSV.trim_end().to_owned(),
    ] {
        assert_eq!(
            first_good_file_engine::process(&variant, DEMO_RECIPE, ""),
            expected
        );
        assert_eq!(inspect(&variant)["headers"][0], "Item Code");
    }
}

#[test]
fn quoted_cells_may_hold_commas_quotes_and_line_breaks() {
    let csv = "SKU,Cases,Pack,Note\n\"SKU-1\",2,6,\"two\nlines, and a comma\"\nSKU-2,1,1,\"say \"\"hi\"\"\"\n";
    assert_eq!(inspect(csv)["rows"], 2);
    let result = processed(csv, &recipe(BINDINGS, demo_steps()), "");
    assert_eq!(row_numbers(&result), [2, 3]);
    assert_eq!(result["total_units"], 13);
}

#[test]
fn empty_lines_are_skipped_but_still_count_as_spreadsheet_rows() {
    // A spreadsheet shows each empty line as an empty row, so row numbers
    // must count them for a rejection to point at the right row.
    let csv = "SKU,Cases,Pack\n\nA,1,1\n\n\nB,1,2\n\n";
    assert_eq!(inspect(csv)["rows"], 2);
    let result = processed(csv, &recipe(BINDINGS, json!([multiply()])), "");
    assert_eq!(row_numbers(&result), [3, 6]);
    assert_eq!(normalized_sku(&result, 3), "A");
    assert_eq!(normalized_sku(&result, 6), "B");
}

fn demo() -> Value {
    serde_json::from_str(DEMO_RECIPE).expect("demo recipe")
}

fn with(pointer: &str, value: Value) -> String {
    let mut document = demo();
    *document.pointer_mut(pointer).expect("pointer") = value;
    document.to_string()
}

fn without(field: &str) -> String {
    let mut document = demo();
    document.as_object_mut().expect("object").remove(field);
    document.to_string()
}

fn step(index: usize, value: Value) -> String {
    with(&format!("/steps/{index}"), value)
}

#[test]
fn malformed_recipes_are_invalid_recipe() {
    let mut extra = demo();
    extra["comment"] = json!("hand-edited");
    let cases: Vec<(String, &str)> = vec![
        (String::new(), "the recipe is not valid JSON"),
        ("not json".to_owned(), "the recipe is not valid JSON"),
        ("{\"version\":".to_owned(), "the recipe is not valid JSON"),
        ("[]".to_owned(), "the recipe must be a JSON object"),
        ("42".to_owned(), "the recipe must be a JSON object"),
        ("{}".to_owned(), "the recipe has no version"),
        (
            with("/version", json!("first-good-file.recipe.v2")),
            "recipe version must be \"first-good-file.recipe.v1\", not \"first-good-file.recipe.v2\"",
        ),
        (
            with("/version", json!(1)),
            "recipe version must be a string",
        ),
        (without("bindings"), "missing field `bindings`"),
        (without("steps"), "missing field `steps`"),
        (extra.to_string(), "unknown field `comment`"),
        (
            with("/bindings", json!("Item Code")),
            "invalid type: string",
        ),
        (
            with("/steps", json!({})),
            "invalid type: map, expected a sequence",
        ),
        (
            with("/steps", json!(null)),
            "invalid type: null, expected a sequence",
        ),
        (
            with("/instructions", json!("strip SKU- from SKU")),
            "invalid type: string",
        ),
        (
            with("/instructions", json!([1])),
            "invalid type: integer `1`",
        ),
        (step(0, json!("strip")), "step 1 must be a JSON object"),
        (
            step(
                0,
                json!({ "op": "strip_prefix", "field": "sku", "prefix": "SKU-", "note": "x" }),
            ),
            "step 1: unknown field `note`",
        ),
        (
            step(1, json!({ "field": "sku" })),
            "step 2: missing field `op`",
        ),
        (
            step(1, json!({ "op": 5 })),
            "step 2: invalid type: integer `5`, expected a string",
        ),
        (
            step(1, json!({ "op": "divide" })),
            "step 2: unknown op \"divide\"; the supported ops are strip_prefix, multiply, reject_duplicates and order",
        ),
        (
            step(
                0,
                json!({ "op": "strip_prefix", "field": "cases", "prefix": "SKU-" }),
            ),
            "step 1 (strip_prefix): field must be \"sku\"",
        ),
        (
            step(0, json!({ "op": "strip_prefix", "prefix": "SKU-" })),
            "step 1 (strip_prefix): field must be \"sku\"",
        ),
        (
            step(0, json!({ "op": "strip_prefix", "field": "sku" })),
            "step 1 (strip_prefix): prefix must be 1 to 32 characters",
        ),
        (
            step(0, strip("")),
            "step 1 (strip_prefix): prefix must be 1 to 32 characters",
        ),
        (
            step(0, strip("SKU\t")),
            "step 1 (strip_prefix): prefix must be printable",
        ),
        (step(0, strip("SKU\n")), "prefix must be printable"),
        (step(0, strip("\u{7f}")), "prefix must be printable"),
        (step(0, strip("A\u{a0}")), "prefix must be printable"),
        (
            step(
                0,
                json!({ "op": "strip_prefix", "field": "sku", "prefix": "SKU-", "rejected": "first" }),
            ),
            "step 1 (strip_prefix): unexpected field \"rejected\"",
        ),
        (
            step(
                1,
                json!({ "op": "multiply", "left": "units_per_case", "right": "cases", "into": "units" }),
            ),
            "step 2 (multiply): left must be \"cases\"",
        ),
        (
            step(
                1,
                json!({ "op": "multiply", "left": "cases", "right": "pack", "into": "units" }),
            ),
            "step 2 (multiply): right must be \"units_per_case\"",
        ),
        (
            step(
                1,
                json!({ "op": "multiply", "left": "cases", "right": "units_per_case" }),
            ),
            "step 2 (multiply): into must be \"units\"",
        ),
        (
            step(
                1,
                json!({ "op": "multiply", "left": "cases", "right": "units_per_case", "into": "units", "field": "sku" }),
            ),
            "step 2 (multiply): unexpected field \"field\"",
        ),
        (
            step(2, json!({ "op": "reject_duplicates", "field": "cases" })),
            "step 3 (reject_duplicates): field must be \"sku\"",
        ),
        (
            step(3, json!({ "op": "order", "rejected": "middle" })),
            "step 4 (order): rejected must be \"first\" or \"last\"",
        ),
        (
            step(3, json!({ "op": "order" })),
            "step 4 (order): rejected must be \"first\" or \"last\"",
        ),
        (
            with("/steps", json!([order("first"), multiply()])),
            "step 1 (order): order must be the last step",
        ),
        (
            with("/steps", json!([multiply(), multiply()])),
            "step 2 (multiply): a recipe can have only one multiply step",
        ),
        (
            with("/steps", json!([dedupe(), multiply(), dedupe()])),
            "step 3 (reject_duplicates): a recipe can have only one reject_duplicates step",
        ),
        (
            with("/steps", json!([order("first"), order("last")])),
            "step 2 (order): a recipe can have only one order step",
        ),
    ];
    for (text, fragment) in cases {
        assert_error(&process(STOCK_CSV, &text, ""), "invalid_recipe", fragment);
    }
}

#[test]
fn printable_prefixes_may_hold_plain_spaces_and_any_script() {
    for prefix in ["SKU ", "Ref: ", "品番-", "#"] {
        let sku = format!("{prefix}42");
        let csv = table(&[[sku.as_str(), "1", "1"]]);
        let result = processed(&csv, &recipe(BINDINGS, json!([strip(prefix)])), "");
        assert_eq!(normalized_sku(&result, 2), "42", "prefix {prefix:?}");
    }
}

#[test]
fn instructions_may_be_left_out() {
    let result = processed(STOCK_CSV, &without("instructions"), "");
    assert_eq!(result["total_units"], 32);
}

#[test]
fn malformed_edits_are_invalid_edits() {
    let cases = [
        (
            "not json",
            "edits must be a JSON object mapping row numbers to cell text",
        ),
        (
            "[]",
            "edits must be a JSON object mapping row numbers to cell text",
        ),
        ("\"2\"", "edits must be a JSON object"),
        (r#"{"abc":{}}"#, "edit key \"abc\" is not a row number"),
        (
            r#"{"02":{"cases":"1"}}"#,
            "edit key \"02\" is not a row number",
        ),
        (r#"{"-2":{}}"#, "edit key \"-2\" is not a row number"),
        (r#"{"+2":{}}"#, "edit key \"+2\" is not a row number"),
        (r#"{" 2":{}}"#, "edit key \" 2\" is not a row number"),
        (r#"{"":{}}"#, "edit key \"\" is not a row number"),
        (r#"{"99999999999999999999999":{}}"#, "is not a row number"),
        (
            r#"{"1":{"cases":"1"}}"#,
            "there is an edit for row 1, but the data rows are 2 to 7",
        ),
        (
            r#"{"8":{"cases":"1"}}"#,
            "there is an edit for row 8, but the data rows are 2 to 7",
        ),
        (
            r#"{"2":{"description":"x"}}"#,
            "unknown field `description`",
        ),
        (
            r#"{"2":{"cases":3}}"#,
            "invalid type: integer `3`, expected a string",
        ),
        (r#"{"2":"3"}"#, "invalid type: string \"3\""),
    ];
    for (edits, fragment) in cases {
        assert_error(
            &process(STOCK_CSV, DEMO_RECIPE, edits),
            "invalid_edits",
            fragment,
        );
    }
    assert_error(
        &process(DEMO_HEADER, DEMO_RECIPE, r#"{"2":{"cases":"1"}}"#),
        "invalid_edits",
        "there is an edit for row 2, but the CSV has no data rows",
    );
}

#[test]
fn empty_text_null_and_empty_objects_mean_no_edits() {
    let plain = first_good_file_engine::process(STOCK_CSV, DEMO_RECIPE, "{}");
    for edits in [
        "",
        "  \n",
        "null",
        " {} ",
        r#"{"3":{}}"#,
        r#"{"3":{"cases":null}}"#,
    ] {
        assert_eq!(
            first_good_file_engine::process(STOCK_CSV, DEMO_RECIPE, edits),
            plain,
            "edits {edits:?}"
        );
    }
}

#[test]
fn problems_are_reported_in_a_fixed_order() {
    let (bad_csv, bad_recipe, bad_edits) = ("a,b\n\"1\n", "{", "[");
    let unknown = recipe(["SKU", "Cases", "Pack Size"], demo_steps());
    assert_error(
        &process(bad_csv, bad_recipe, bad_edits),
        "invalid_csv",
        "row 2",
    );
    assert_error(
        &process(STOCK_CSV, bad_recipe, bad_edits),
        "invalid_recipe",
        "JSON",
    );
    assert_error(
        &process(STOCK_CSV, &unknown, bad_edits),
        "unknown_header",
        "SKU",
    );
    assert_error(
        &process(STOCK_CSV, DEMO_RECIPE, bad_edits),
        "invalid_edits",
        "edits",
    );
    assert_error(
        &export(bad_csv, bad_recipe, bad_edits, "all"),
        "invalid_request",
        "which",
    );
}

#[test]
fn successful_envelopes_have_the_documented_fields_in_order() {
    let text = first_good_file_engine::process(STOCK_CSV, DEMO_RECIPE, "");
    let keys = [
        "\"ok\":true",
        "\"headers\":",
        "\"bindings\":",
        "\"rows\":",
        "\"accepted\":",
        "\"rejected\":",
        "\"total_units\":",
        "\"total_units_overflow\":",
        "\"order\":",
        "\"edited\":",
        "\"blank_rows\":",
    ];
    let positions: Vec<usize> = keys
        .iter()
        .map(|key| text.find(key).unwrap_or_else(|| panic!("{key} missing")))
        .collect();
    assert!(positions.windows(2).all(|pair| pair[0] < pair[1]), "{text}");
    assert!(text.starts_with("{\"ok\":true,"));
    let result = parse(&text);
    assert_eq!(result.as_object().expect("object").len(), keys.len());
    for row_value in result["rows"].as_array().expect("rows") {
        let fields: Vec<&str> = row_value
            .as_object()
            .expect("row")
            .keys()
            .map(String::as_str)
            .collect();
        assert_eq!(fields.len(), 5);
        for field in ["row", "disposition", "original", "normalized", "reasons"] {
            assert!(fields.contains(&field));
        }
    }
    assert!(
        first_good_file_engine::inspect(STOCK_CSV)
            .starts_with("{\"ok\":true,\"headers\":[\"Item Code\"")
    );
    assert!(
        first_good_file_engine::export_csv(STOCK_CSV, DEMO_RECIPE, "", "accepted")
            .starts_with("{\"ok\":true,\"filename\":\"accepted.csv\",\"csv\":\"sku,")
    );
}

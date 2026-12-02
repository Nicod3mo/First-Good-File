//! Spreadsheet row numbers and blank rows: every row keeps the number a
//! spreadsheet shows for it, so a rejection points at the right row.

mod common;

use common::*;
use serde_json::json;

fn multiply_only() -> String {
    recipe(BINDINGS, json!([multiply()]))
}

#[test]
fn rows_are_numbered_from_2_after_the_header() {
    let csv = table(&[["A", "1", "1"], ["B", "1", "1"], ["C", "1", "1"]]);
    let result = processed(&csv, &multiply_only(), "");
    assert_eq!(row_numbers(&result), [2, 3, 4]);
}

#[test]
fn empty_lines_count_as_rows_with_any_line_ending() {
    for newline in ["\n", "\r\n", "\r"] {
        let csv = ["SKU,Cases,Pack", "A,1,1", "", "B,x,1", "", "", "C,1,1", ""].join(newline);
        let result = processed(&csv, &multiply_only(), "");
        assert_eq!(row_numbers(&result), [2, 4, 7], "line ending {newline:?}");
        assert_eq!(disposition(&result, 4), "rejected");
        assert_eq!(
            reasons(&result, 4),
            ["cases must be a whole number of 0 or more"]
        );
    }
}

#[test]
fn empty_lines_before_the_header_count_too() {
    let csv = "\n\nSKU,Cases,Pack\nA,1,1\n";
    let result = processed(csv, &multiply_only(), "");
    assert_eq!(row_numbers(&result), [4]);
}

#[test]
fn a_line_break_inside_a_quoted_cell_stays_in_its_row() {
    let csv = "SKU,Cases,Pack\n\"A\nsecond line\",1,1\n\"B\r\nx\",1,1\n\nC,1,1\n";
    let result = processed(csv, &multiply_only(), "");
    assert_eq!(row_numbers(&result), [2, 3, 5]);
    assert_eq!(normalized_sku(&result, 2), "A\nsecond line");
    assert_eq!(normalized_sku(&result, 5), "C");

    let header = "\"Stock\nkeeping unit\",Cases,Pack\nA,1,1\nB,1,1\n";
    let steps = recipe(
        ["Stock\nkeeping unit", "Cases", "Pack"],
        json!([multiply()]),
    );
    assert_eq!(row_numbers(&processed(header, &steps, "")), [2, 3]);
}

#[test]
fn rows_whose_cells_are_all_blank_are_skipped_and_counted() {
    // Spreadsheet exports often end with rows of empty cells.
    let csv = "SKU,Cases,Pack\nA,1,1\n,,\n  , ,\t\nB,2,3\n\"\",\"\",\"\"\n";
    let result = processed(csv, &multiply_only(), "");
    assert_eq!(row_numbers(&result), [2, 5]);
    assert_eq!(result["blank_rows"], 3);
    assert_eq!(result["accepted"], 2);
    assert_eq!(result["rejected"], 0);
    assert_eq!(result["total_units"], 7);

    let inspected = inspect(csv);
    assert_eq!(inspected["rows"], 2);
    assert_eq!(inspected["blank_rows"], 3);
}

#[test]
fn a_blank_row_of_any_width_is_skipped_but_other_short_rows_are_rejected() {
    let csv = "SKU,Cases,Pack\nA,1,1\n   \nB,1,1\n";
    let result = processed(csv, &multiply_only(), "");
    assert_eq!(row_numbers(&result), [2, 4]);
    assert_eq!(result["blank_rows"], 1);

    let short = processed("SKU,Cases,Pack\nA,1,1\n\nB,1\n", &multiply_only(), "");
    assert_eq!(
        reasons(&short, 4),
        [
            "the row has 2 cells but the header row has 3 cells",
            "units per case is missing"
        ]
    );
}

#[test]
fn a_row_with_any_text_is_judged_not_skipped() {
    let csv = "SKU,Cases,Pack,Notes\nA,1,1,\n,,,see supplier\n";
    let steps = recipe(BINDINGS, json!([multiply()]));
    let result = processed(csv, &steps, "");
    assert_eq!(row_numbers(&result), [2, 3]);
    assert_eq!(result["blank_rows"], 0);
    assert_eq!(
        reasons(&result, 3),
        [
            "SKU is missing",
            "cases must be a whole number of 0 or more",
            "units per case is missing"
        ]
    );
}

#[test]
fn duplicate_reasons_and_edits_use_spreadsheet_row_numbers() {
    let csv = "SKU,Cases,Pack\nA,1,1\n\n,,\nA,2,2\n";
    let steps = recipe(BINDINGS, json!([multiply(), dedupe()]));
    let result = processed(csv, &steps, "");
    assert_eq!(row_numbers(&result), [2, 5]);
    assert_eq!(reasons(&result, 5), ["duplicate SKU A (rows 2, 5)"]);

    let edited = processed(csv, &steps, r#"{"5":{"sku":"B"}}"#);
    assert_eq!(edited["accepted"], 2);
    assert_eq!(edited["edited"], json!([5]));
    assert_eq!(normalized_sku(&edited, 5), "B");
}

#[test]
fn edits_must_name_a_data_row() {
    let csv = "SKU,Cases,Pack\nA,1,1\n\n,,\nB,1,1\n";
    for (edits, fragment) in [
        (
            r#"{"3":{"cases":"2"}}"#,
            "there is an edit for row 3, but row 3 is blank",
        ),
        (
            r#"{"4":{"cases":"2"}}"#,
            "there is an edit for row 4, but row 4 is blank",
        ),
        (r#"{"6":{"cases":"2"}}"#, "the data rows are 2 to 5"),
        (r#"{"1":{"cases":"2"}}"#, "the data rows are 2 to 5"),
    ] {
        assert_error(
            &process(csv, &multiply_only(), edits),
            "invalid_edits",
            fragment,
        );
    }
    assert_error(
        &process(
            "SKU,Cases,Pack\n,,\n",
            &multiply_only(),
            r#"{"2":{"sku":"A"}}"#,
        ),
        "invalid_edits",
        "the CSV has no data rows",
    );
}

#[test]
fn exports_carry_spreadsheet_row_numbers() {
    let csv = "SKU,Cases,Pack\nA,1,1\n\n,,\nB,x,1\n";
    assert_eq!(
        exported(csv, &multiply_only(), "", "rejected"),
        "row,sku,cases,units_per_case,reason\n5,B,x,1,cases must be a whole number of 0 or more\n"
    );
}

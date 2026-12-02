//! accepted.csv and rejected.csv: exact text, quoting, edits and ordering.

mod common;

use common::*;
use serde_json::{Value, json};

const DEMO_ACCEPTED: &str = "sku,cases,units_per_case,units\n\
1001,2,6,12\n\
1002,3,4,12\n\
1003,1,8,8\n";

const DEMO_REJECTED: &str = "row,sku,cases,units_per_case,reason\n\
5,SKU-2001,5,6,\"duplicate SKU 2001 (rows 5, 6)\"\n\
6,2001,2,6,\"duplicate SKU 2001 (rows 5, 6)\"\n\
7,SKU-3001,4,,units per case is missing\n";

#[test]
fn accepted_export_of_the_demo() {
    assert_eq!(
        export(STOCK_CSV, DEMO_RECIPE, "{}", "accepted"),
        json!({ "ok": true, "filename": "accepted.csv", "csv": DEMO_ACCEPTED })
    );
}

#[test]
fn rejected_export_of_the_demo() {
    assert_eq!(
        export(STOCK_CSV, DEMO_RECIPE, "{}", "rejected"),
        json!({ "ok": true, "filename": "rejected.csv", "csv": DEMO_REJECTED })
    );
}

#[test]
fn demo_exports_parse_back_to_three_data_rows_each() {
    let accepted = records(&exported(STOCK_CSV, DEMO_RECIPE, "", "accepted"));
    assert_eq!(accepted.len(), 3);
    let units: u64 = accepted
        .iter()
        .map(|record| record[3].parse::<u64>().expect("units"))
        .sum();
    assert_eq!(units, 32);

    let rejected = records(&exported(STOCK_CSV, DEMO_RECIPE, "", "rejected"));
    assert_eq!(rejected.len(), 3);
    let rows: Vec<&str> = rejected.iter().map(|record| record[0].as_str()).collect();
    assert_eq!(rows, ["5", "6", "7"]);
    assert_eq!(rejected[2][4], "units per case is missing");
}

#[test]
fn exports_reflect_edits() {
    let edits = r#"{"2":{"cases":"3"}}"#;
    assert_eq!(
        exported(STOCK_CSV, DEMO_RECIPE, edits, "accepted"),
        "sku,cases,units_per_case,units\n1001,3,6,18\n1002,3,4,12\n1003,1,8,8\n"
    );
    let edits = r#"{"7":{"cases":" 4x"}}"#;
    assert!(
        exported(STOCK_CSV, DEMO_RECIPE, edits, "rejected").ends_with(
            "7,SKU-3001, 4x,,cases must be a whole number of 0 or more; units per case is missing\n"
        )
    );
}

#[test]
fn exports_are_in_file_order_whatever_the_display_order() {
    let mut recipe: Value = serde_json::from_str(DEMO_RECIPE).expect("demo recipe");
    for step in [Some(order("last")), Some(order("first")), None] {
        let steps = recipe["steps"].as_array_mut().expect("steps");
        steps.truncate(3);
        steps.extend(step);
        let text = recipe.to_string();
        assert_eq!(exported(STOCK_CSV, &text, "", "accepted"), DEMO_ACCEPTED);
        assert_eq!(exported(STOCK_CSV, &text, "", "rejected"), DEMO_REJECTED);
    }
}

#[test]
fn several_reasons_are_joined_with_semicolons() {
    let csv = table(&[["", "-1", ""]]);
    let text = exported(&csv, &recipe(BINDINGS, json!([multiply()])), "", "rejected");
    assert_eq!(
        text,
        "row,sku,cases,units_per_case,reason\n\
         2,,-1,,SKU is missing; cases must be a whole number of 0 or more; units per case is missing\n"
    );
}

#[test]
fn cells_with_commas_quotes_and_line_breaks_are_quoted() {
    let csv = "SKU,Cases,Pack\n\"A,1\",1,1\n\"B\"\"2\",1,1\n\"C\n3\",1,1\n\"D\r4\",x,1\n";
    let steps = recipe(BINDINGS, json!([multiply()]));
    assert_eq!(
        exported(csv, &steps, "", "accepted"),
        "sku,cases,units_per_case,units\n\"A,1\",1,1,1\n\"B\"\"2\",1,1,1\n\"C\n3\",1,1,1\n"
    );
    assert_eq!(
        exported(csv, &steps, "", "rejected"),
        "row,sku,cases,units_per_case,reason\n5,\"D\r4\",x,1,cases must be a whole number of 0 or more\n"
    );
}

#[test]
fn original_text_is_exported_as_typed() {
    let csv = table(&[[" SKU-7 ", " 2.5 ", "-1"]]);
    let steps = recipe(BINDINGS, json!([strip("SKU-"), multiply()]));
    assert_eq!(
        exported(&csv, &steps, "", "rejected"),
        "row,sku,cases,units_per_case,reason\n\
         2, SKU-7 , 2.5 ,-1,cases must be a whole number of 0 or more; units per case must be a whole number of 1 or more\n"
    );
}

#[test]
fn formula_skus_stay_out_of_the_feed_and_rejected_cells_open_as_text() {
    let csv = table(&[
        ["=HYPERLINK(\"http://example.test\",\"open\")", "1", "1"],
        ["@SUM(1+1)", "1", "1"],
        ["OK-1", "=2*3", "-1+2"],
        ["\t=1+1", "-1", "+3"],
        [" +44 100", " =1", "\rx"],
        ["OK-2", "2", "3"],
    ]);
    let steps = recipe(BINDINGS, json!([multiply()]));
    assert_eq!(
        exported(&csv, &steps, "", "accepted"),
        "sku,cases,units_per_case,units\nOK-2,2,3,6\n"
    );
    assert_eq!(
        exported(&csv, &steps, "", "rejected"),
        "row,sku,cases,units_per_case,reason\n\
         2,\"'=HYPERLINK(\"\"http://example.test\"\",\"\"open\"\")\",1,1,\"SKU starts with \"\"=\"\", which spreadsheets run as a formula\"\n\
         3,'@SUM(1+1),1,1,\"SKU starts with \"\"@\"\", which spreadsheets run as a formula\"\n\
         4,OK-1,'=2*3,'-1+2,cases must be a whole number of 0 or more; units per case must be a whole number of 1 or more\n\
         5,'\t=1+1,-1,+3,\"SKU starts with \"\"=\"\", which spreadsheets run as a formula; cases must be a whole number of 0 or more; units per case must be a whole number of 1 or more\"\n\
         6,' +44 100,' =1,\"'\rx\",\"SKU starts with \"\"+\"\", which spreadsheets run as a formula; cases must be a whole number of 0 or more; units per case must be a whole number of 1 or more\"\n"
    );
}

#[test]
fn plain_numbers_and_ordinary_text_are_never_prefixed() {
    let csv = table(&[
        ["SKU-1", "1", "1"],
        ["1-2-3", "2", "3"],
        ["a=b", "3", "4"],
        ["-5", "1", "1"],
        ["x", "-0.5", "+.5"],
        ["y", "-12", "-"],
    ]);
    let steps = recipe(BINDINGS, json!([multiply()]));
    assert_eq!(
        exported(&csv, &steps, "", "accepted"),
        "sku,cases,units_per_case,units\nSKU-1,1,1,1\n1-2-3,2,3,6\na=b,3,4,12\n-5,1,1,1\n"
    );
    let rejected = records(&exported(&csv, &steps, "", "rejected"));
    let cells: Vec<[&str; 3]> = rejected
        .iter()
        .map(|record| [record[1].as_str(), record[2].as_str(), record[3].as_str()])
        .collect();
    assert_eq!(cells, [["x", "-0.5", "+.5"], ["y", "-12", "'-"]]);
}

#[test]
fn exports_are_comma_separated_whatever_the_upload_used() {
    let csv = "SKU;Cases;Pack\nA;2;3\nB;x;1\n";
    let steps = recipe(BINDINGS, json!([multiply()]));
    assert_eq!(
        exported(csv, &steps, "", "accepted"),
        "sku,cases,units_per_case,units\nA,2,3,6\n"
    );
    assert_eq!(
        exported(csv, &steps, "", "rejected"),
        "row,sku,cases,units_per_case,reason\n3,B,x,1,cases must be a whole number of 0 or more\n"
    );
}

#[test]
fn accepted_export_without_multiply_leaves_units_empty() {
    let csv = table(&[["SKU-1", "2", "6"]]);
    let steps = recipe(BINDINGS, json!([strip("SKU-")]));
    assert_eq!(
        exported(&csv, &steps, "", "accepted"),
        "sku,cases,units_per_case,units\n1,2,6,\n"
    );
}

#[test]
fn empty_exports_hold_only_the_header_row() {
    let csv = table(&[["", "1", "1"]]);
    let steps = recipe(BINDINGS, json!([multiply()]));
    assert_eq!(
        exported(&csv, &steps, "", "accepted"),
        "sku,cases,units_per_case,units\n"
    );
    let csv = table(&[["A", "1", "1"]]);
    assert_eq!(
        exported(&csv, &steps, "", "rejected"),
        "row,sku,cases,units_per_case,reason\n"
    );
}

#[test]
fn only_accepted_or_rejected_can_be_exported() {
    for which in ["", "both", "Accepted", "accepted.csv", " rejected"] {
        assert_error(
            &export(STOCK_CSV, DEMO_RECIPE, "{}", which),
            "invalid_request",
            "which must be \"accepted\" or \"rejected\"",
        );
    }
}

#[test]
fn exports_report_input_errors_like_process() {
    let unknown = recipe(["SKU", "Cases", "Pack Size"], demo_steps());
    assert_error(
        &export(STOCK_CSV, &unknown, "{}", "accepted"),
        "unknown_header",
        "binding sku names \"SKU\"",
    );
    assert_error(
        &export("a,b\n\"1\n", DEMO_RECIPE, "{}", "rejected"),
        "invalid_csv",
        "row 2 opens a quoted cell that is never closed",
    );
}

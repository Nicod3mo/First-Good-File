//! Separators: comma, semicolon and tab files are read alike, inspect reports
//! which separator it found, and exports are always comma-separated.

mod common;

use common::*;
use serde_json::json;

fn multiply_only() -> String {
    recipe(BINDINGS, json!([multiply()]))
}

#[test]
fn a_semicolon_file_is_read_like_a_comma_file() {
    // Spreadsheets in many locales save "CSV" with semicolons.
    let csv = "SKU;Cases;Pack\nA;2;3\n\"B;1\";1;4\nC;2,5;1\n";
    let inspected = inspect(csv);
    assert_eq!(inspected["delimiter"], ";");
    assert_eq!(inspected["headers"], json!(["SKU", "Cases", "Pack"]));
    assert_eq!(inspected["rows"], 3);

    let result = processed(csv, &multiply_only(), "");
    assert_eq!(normalized_sku(&result, 3), "B;1");
    assert_eq!(result["accepted"], 2);
    assert_eq!(result["total_units"], 10);
    // A decimal comma is not a whole number.
    assert_eq!(
        reasons(&result, 4),
        ["cases must be a whole number of 0 or more"]
    );
}

#[test]
fn a_quote_inside_a_header_cell_does_not_hide_the_separators() {
    // As for the reader, only a quote that starts a cell opens a quoted cell.
    for (csv, delimiter) in [
        ("Width 5\";SKU;Cases;Pack\nx;A;1;1\n", ";"),
        ("Width 5\"\tSKU\tCases\tPack\nx\tA\t1\t1\n", "\t"),
        ("Size \"L\",SKU;x,Cases,Pack\nx,A,1,1\n", ","),
    ] {
        let inspected = inspect(csv);
        assert_eq!(inspected["delimiter"], delimiter, "{csv:?}");
        assert_eq!(
            inspected["headers"].as_array().map(Vec::len),
            Some(4),
            "{csv:?}"
        );
    }
    // A doubled quote inside a quoted cell is a literal quote, not its end.
    let quoted = "\"Pack \"\"6;1\"\"\";SKU;Cases\n1;A;2\n";
    assert_eq!(inspect(quoted)["delimiter"], ";");
    assert_eq!(inspect(quoted)["headers"][0], "Pack \"6;1\"");
}

#[test]
fn a_tab_separated_file_is_read_too() {
    let csv = "SKU\tCases\tPack\nA\t2\t3\nB, large\t1\t1\n";
    assert_eq!(inspect(csv)["delimiter"], "\t");
    let result = processed(csv, &multiply_only(), "");
    assert_eq!(normalized_sku(&result, 3), "B, large");
    assert_eq!(result["total_units"], 7);
}

#[test]
fn commas_win_ties_and_quoted_separators_do_not_count() {
    let quoted = "SKU,\"Cases; boxes; packs\",Pack\nA,1,1\n";
    assert_eq!(inspect(quoted)["delimiter"], ",");
    assert_eq!(
        inspect(quoted)["headers"],
        json!(["SKU", "Cases; boxes; packs", "Pack"])
    );

    let tie = "SKU;code,Cases\nA,1\n";
    assert_eq!(inspect(tie)["delimiter"], ",");
    assert_eq!(inspect(tie)["headers"], json!(["SKU;code", "Cases"]));

    // A single column has no separator to find.
    assert_eq!(inspect("SKU\nA\n")["delimiter"], ",");
}

#[test]
fn the_separator_comes_from_the_header_row_after_any_empty_lines() {
    let csv = "\n\nSKU;Cases;Pack\nA;1;1\n";
    assert_eq!(inspect(csv)["delimiter"], ";");
    assert_eq!(row_numbers(&processed(csv, &multiply_only(), "")), [4]);

    // A byte order mark before a semicolon header is ignored as usual.
    let marked = "\u{feff}SKU;Cases;Pack\nA;1;1\n";
    assert_eq!(inspect(marked)["headers"], json!(["SKU", "Cases", "Pack"]));
}

#[test]
fn a_row_that_misses_the_separator_is_rejected_not_misread() {
    // One row typed with commas in a semicolon file lands in a single cell.
    let csv = "SKU;Cases;Pack\nA;1;1\nB,2,3\n";
    let result = processed(csv, &multiply_only(), "");
    assert_eq!(disposition(&result, 2), "accepted");
    assert_eq!(
        reasons(&result, 3)[0],
        "the row has 1 cell but the header row has 3 cells"
    );
}

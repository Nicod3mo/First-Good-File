//! How rows are judged: whole numbers, checked arithmetic, SKU stripping,
//! duplicates after normalization, several reasons per row and ordering.

mod common;

use common::*;
use serde_json::{Value, json};

const CASES_INVALID: &str = "cases must be a whole number of 0 or more";
const PACK_MISSING: &str = "units per case is missing";
const PACK_INVALID: &str = "units per case must be a whole number of 1 or more";

fn multiply_only() -> String {
    recipe(BINDINGS, json!([multiply()]))
}

/// 2^53 - 1: the largest whole number the browser shows exactly.
const MAX: &str = "9007199254740991";

#[test]
fn units_overflow_rejects_the_row_instead_of_panicking() {
    let csv = table(&[
        ["A", "4294967296", "4294967296"],
        ["B", MAX, "1"],
        ["C", MAX, "2"],
        ["D", "94906266", "94906267"],
    ]);
    let result = processed(&csv, &multiply_only(), "");
    assert_eq!(reasons(&result, 2), ["units overflow"]);
    assert_eq!(
        row(&result, 2)["normalized"],
        json!({ "sku": "A", "cases": 4_294_967_296_u64, "units_per_case": 4_294_967_296_u64, "units": null })
    );
    assert_eq!(disposition(&result, 3), "accepted");
    assert_eq!(
        row(&result, 3)["normalized"]["units"],
        first_good_file_engine::limits::MAX_WHOLE_NUMBER
    );
    assert_eq!(reasons(&result, 4), ["units overflow"]);
    // 94906266 x 94906267 = 9007199326062822: fits in 64 bits, not below 2^53.
    assert_eq!(reasons(&result, 5), ["units overflow"]);
    assert_eq!(
        result["total_units"],
        first_good_file_engine::limits::MAX_WHOLE_NUMBER
    );
    assert_eq!(result["total_units_overflow"], false);
}

#[test]
fn numbers_beyond_the_exact_range_are_rejected_with_a_reason() {
    let csv = table(&[
        ["A", "18446744073709551616", "1"],
        ["B", "1", "99999999999999999999999"],
        ["C", "9007199254740992", "1"],
        ["D", "1", "9007199254740992"],
        ["E", MAX, "1"],
    ]);
    let result = processed(&csv, &multiply_only(), "");
    assert_eq!(reasons(&result, 2), ["cases is too large"]);
    assert_eq!(row(&result, 2)["normalized"]["cases"], Value::Null);
    assert_eq!(reasons(&result, 3), ["units per case is too large"]);
    assert_eq!(row(&result, 3)["normalized"]["units_per_case"], Value::Null);
    assert_eq!(reasons(&result, 4), ["cases is too large"]);
    assert_eq!(reasons(&result, 5), ["units per case is too large"]);
    assert_eq!(disposition(&result, 6), "accepted");
}

#[test]
fn a_total_that_overflows_is_flagged_instead_of_wrapping() {
    let csv = table(&[["A", MAX, "1"], ["B", "1", "1"]]);
    let result = processed(&csv, &multiply_only(), "");
    assert_eq!(result["accepted"], 2);
    assert_eq!(result["total_units"], Value::Null);
    assert_eq!(result["total_units_overflow"], true);
}

#[test]
fn a_sku_that_a_spreadsheet_would_run_as_a_formula_is_rejected() {
    let csv = table(&[
        ["=1+1", "1", "1"],
        ["SKU-@HOME", "1", "1"],
        [" -A100", "1", "1"],
        ["-100", "1", "1"],
        ["A=B", "1", "1"],
    ]);
    let steps = recipe(BINDINGS, json!([strip("SKU-"), multiply()]));
    let result = processed(&csv, &steps, "");
    let formula =
        |first: &str| format!("SKU starts with \"{first}\", which spreadsheets run as a formula");
    assert_eq!(reasons(&result, 2), [formula("=")]);
    assert_eq!(reasons(&result, 3), [formula("@")]);
    assert_eq!(reasons(&result, 4), [formula("-")]);
    // A plain number is not a formula, and "=" later in a SKU is harmless.
    assert_eq!(disposition(&result, 5), "accepted");
    assert_eq!(disposition(&result, 6), "accepted");

    // A recipe can strip such a prefix, and an edit can fix the SKU.
    let stripped = processed(&csv, &recipe(BINDINGS, json!([strip("="), multiply()])), "");
    assert_eq!(disposition(&stripped, 2), "accepted");
    let edited = processed(&csv, &steps, r#"{"4":{"sku":"A100"}}"#);
    assert_eq!(disposition(&edited, 4), "accepted");
}

#[test]
fn cases_must_be_a_whole_number_of_zero_or_more() {
    let invalid = [
        "-1", "-0", "+2", "2.5", "2.0", ".5", "1e3", "", "   ", "2 0", "two", "0x10", "1,000",
        "\u{663}", "\u{ff12}",
    ];
    for text in invalid {
        let result = processed(&table(&[["A", text, "6"]]), &multiply_only(), "");
        assert_eq!(reasons(&result, 2), [CASES_INVALID], "cases {text:?}");
        assert_eq!(row(&result, 2)["original"]["cases"], text);
        assert_eq!(row(&result, 2)["normalized"]["cases"], Value::Null);
        assert_eq!(row(&result, 2)["normalized"]["units"], Value::Null);
    }
    for (text, cases) in [("0", 0), ("7", 7), (" 7 ", 7), ("007", 7), ("\t12\t", 12)] {
        let result = processed(&table(&[["A", text, "6"]]), &multiply_only(), "");
        assert_eq!(disposition(&result, 2), "accepted", "cases {text:?}");
        assert_eq!(row(&result, 2)["original"]["cases"], text);
        assert_eq!(row(&result, 2)["normalized"]["cases"], cases);
        assert_eq!(row(&result, 2)["normalized"]["units"], cases * 6);
    }
}

#[test]
fn units_per_case_must_be_a_whole_number_of_one_or_more() {
    for text in ["", "  "] {
        let result = processed(&table(&[["A", "1", text]]), &multiply_only(), "");
        assert_eq!(reasons(&result, 2), [PACK_MISSING], "pack {text:?}");
    }
    for text in ["0", "00", "-6", "+6", "6.0", "six", "1/2", "6 pack"] {
        let result = processed(&table(&[["A", "1", text]]), &multiply_only(), "");
        assert_eq!(reasons(&result, 2), [PACK_INVALID], "pack {text:?}");
        assert_eq!(row(&result, 2)["normalized"]["units_per_case"], Value::Null);
    }
    for (text, pack) in [("1", 1), ("24", 24), (" 6 ", 6)] {
        let result = processed(&table(&[["A", "2", text]]), &multiply_only(), "");
        assert_eq!(disposition(&result, 2), "accepted", "pack {text:?}");
        assert_eq!(row(&result, 2)["normalized"]["units_per_case"], pack);
    }
}

#[test]
fn a_sku_is_required() {
    let steps = json!([strip("SKU-"), multiply()]);
    let result = processed(
        &table(&[["", "1", "1"], ["   ", "1", "1"], ["SKU-", "1", "1"]]),
        &recipe(BINDINGS, steps),
        "",
    );
    for number in [2, 3, 4] {
        assert_eq!(reasons(&result, number), ["SKU is missing"]);
        assert_eq!(normalized_sku(&result, number), "");
    }
}

#[test]
fn one_row_can_fail_for_several_reasons_in_a_fixed_order() {
    let result = processed(
        &table(&[["", "-1", "0"], ["X", "", ""], ["X", "1", "1"]]),
        &recipe(BINDINGS, json!([multiply(), dedupe()])),
        "",
    );
    assert_eq!(
        reasons(&result, 2),
        ["SKU is missing", CASES_INVALID, PACK_INVALID]
    );
    assert_eq!(
        reasons(&result, 3),
        [CASES_INVALID, PACK_MISSING, "duplicate SKU X (rows 3, 4)"]
    );
    assert_eq!(reasons(&result, 4), ["duplicate SKU X (rows 3, 4)"]);
}

#[test]
fn strip_removes_the_prefix_only_when_the_sku_starts_with_it() {
    let skus = [
        ("SKU-1001", "1001"),
        ("1002", "1002"),
        ("XSKU-1003", "XSKU-1003"),
        ("sku-1004", "sku-1004"),
        ("  SKU-1005  ", "1005"),
        ("SKU-SKU-1006", "SKU-1006"),
        ("SKU- 1007", "1007"),
        ("1008-SKU-", "1008-SKU-"),
    ];
    let rows: Vec<[&str; 3]> = skus.iter().map(|(sku, _)| [*sku, "1", "1"]).collect();
    let result = processed(
        &table(&rows),
        &recipe(BINDINGS, json!([strip("SKU-"), multiply()])),
        "",
    );
    for (number, (original, normalized)) in (2..).zip(skus) {
        assert_eq!(row(&result, number)["original"]["sku"], original);
        assert_eq!(normalized_sku(&result, number), normalized, "{original:?}");
        assert_eq!(disposition(&result, number), "accepted");
    }
}

#[test]
fn strip_steps_run_in_recipe_order() {
    let csv = table(&[["SKU-A1", "1", "1"]]);
    let forward = processed(
        &csv,
        &recipe(BINDINGS, json!([strip("SKU-"), strip("A")])),
        "",
    );
    assert_eq!(normalized_sku(&forward, 2), "1");
    let reverse = processed(
        &csv,
        &recipe(BINDINGS, json!([strip("A"), strip("SKU-")])),
        "",
    );
    assert_eq!(normalized_sku(&reverse, 2), "A1");
}

#[test]
fn duplicates_are_found_only_after_normalization() {
    let csv = table(&[["SKU-2001", "5", "6"], ["2001", "2", "6"]]);

    let raw = processed(&csv, &recipe(BINDINGS, json!([multiply(), dedupe()])), "");
    assert_eq!(raw["accepted"], 2);

    let normalized = processed(
        &csv,
        &recipe(BINDINGS, json!([strip("SKU-"), multiply(), dedupe()])),
        "",
    );
    assert_eq!(normalized["accepted"], 0);
    assert_eq!(reasons(&normalized, 2), ["duplicate SKU 2001 (rows 2, 3)"]);
    assert_eq!(reasons(&normalized, 3), ["duplicate SKU 2001 (rows 2, 3)"]);
}

#[test]
fn duplicate_matching_is_case_sensitive_and_ignores_surrounding_spaces() {
    let csv = table(&[
        ["ab", "1", "1"],
        ["AB", "1", "1"],
        [" 7 ", "1", "1"],
        ["7", "1", "1"],
    ]);
    let result = processed(&csv, &recipe(BINDINGS, json!([dedupe()])), "");
    assert_eq!(disposition(&result, 2), "accepted");
    assert_eq!(disposition(&result, 3), "accepted");
    assert_eq!(reasons(&result, 4), ["duplicate SKU 7 (rows 4, 5)"]);
    assert_eq!(reasons(&result, 5), ["duplicate SKU 7 (rows 4, 5)"]);
}

#[test]
fn every_row_of_a_duplicate_group_fails_even_rows_invalid_for_other_reasons() {
    let csv = table(&[
        ["X", "1", "1"],
        ["Y", "1", "1"],
        ["X", "2", ""],
        ["X", "3", "1"],
    ]);
    let result = processed(&csv, &recipe(BINDINGS, json!([multiply(), dedupe()])), "");
    let reason = "duplicate SKU X (rows 2, 4, 5)";
    assert_eq!(reasons(&result, 2), [reason]);
    assert_eq!(disposition(&result, 3), "accepted");
    assert_eq!(reasons(&result, 4), [PACK_MISSING, reason]);
    assert_eq!(reasons(&result, 5), [reason]);
    assert_eq!(result["total_units"], 1);
}

#[test]
fn rows_without_a_sku_are_not_grouped_as_duplicates() {
    let csv = table(&[["", "1", "1"], ["  ", "1", "1"]]);
    let result = processed(&csv, &recipe(BINDINGS, json!([dedupe()])), "");
    assert_eq!(reasons(&result, 2), ["SKU is missing"]);
    assert_eq!(reasons(&result, 3), ["SKU is missing"]);
}

#[test]
fn without_a_reject_duplicates_step_shared_skus_are_accepted() {
    let csv = table(&[["A", "1", "2"], ["A", "3", "4"]]);
    let result = processed(&csv, &multiply_only(), "");
    assert_eq!(result["accepted"], 2);
    assert_eq!(result["total_units"], 14);
}

#[test]
fn a_large_duplicate_group_lists_twenty_rows_then_a_count() {
    let rows = vec![["Z", "1", "1"]; 25];
    let result = processed(&table(&rows), &recipe(BINDINGS, json!([dedupe()])), "");
    let listed: Vec<String> = (2..=21).map(|number: u32| number.to_string()).collect();
    let expected = format!("duplicate SKU Z (rows {} and 5 more)", listed.join(", "));
    for number in 2..=26 {
        assert_eq!(reasons(&result, number), [expected.as_str()]);
    }
}

#[test]
fn ordering_follows_the_order_step_and_keeps_file_order_within_each_group() {
    let csv = table(&[
        ["A", "1", "1"],
        ["B", "x", "1"],
        ["C", "1", "1"],
        ["D", "1", "0"],
        ["E", "1", "1"],
    ]);
    let cases = [
        (
            json!([multiply(), order("first")]),
            "rejected_first",
            vec![3, 5, 2, 4, 6],
        ),
        (
            json!([multiply(), order("last")]),
            "rejected_last",
            vec![2, 4, 6, 3, 5],
        ),
        (json!([multiply()]), "file", vec![2, 3, 4, 5, 6]),
    ];
    for (steps, mode, expected) in cases {
        let result = processed(&csv, &recipe(BINDINGS, steps), "");
        assert_eq!(result["order"], mode);
        assert_eq!(row_numbers(&result), expected, "{mode}");
        assert_eq!(result["accepted"], 3);
        assert_eq!(result["total_units"], 3);
    }
}

#[test]
fn without_multiply_units_and_total_are_null_but_rows_are_still_validated() {
    let csv = table(&[["SKU-1", "2", "6"], ["SKU-2", "x", "6"]]);
    let result = processed(&csv, &recipe(BINDINGS, json!([strip("SKU-")])), "");
    assert_eq!(result["total_units"], Value::Null);
    assert_eq!(result["total_units_overflow"], false);
    assert_eq!(
        row(&result, 2)["normalized"],
        json!({ "sku": "1", "cases": 2, "units_per_case": 6, "units": null })
    );
    assert_eq!(reasons(&result, 3), [CASES_INVALID]);
}

#[test]
fn zero_cases_is_accepted_with_zero_units() {
    let result = processed(&table(&[["A", "0", "6"]]), &multiply_only(), "");
    assert_eq!(disposition(&result, 2), "accepted");
    assert_eq!(row(&result, 2)["normalized"]["units"], 0);
    assert_eq!(result["total_units"], 0);
}

#[test]
fn step_positions_do_not_change_how_rows_are_judged() {
    let csv = table(&[["SKU-1", "1", "2"], ["1", "1", "2"], ["SKU-2", "3", "4"]]);
    let canonical = processed(
        &csv,
        &recipe(BINDINGS, json!([strip("SKU-"), multiply(), dedupe()])),
        "",
    );
    let shuffled = processed(
        &csv,
        &recipe(BINDINGS, json!([dedupe(), multiply(), strip("SKU-")])),
        "",
    );
    assert_eq!(canonical, shuffled);
    assert_eq!(reasons(&canonical, 2), ["duplicate SKU 1 (rows 2, 3)"]);
    assert_eq!(canonical["total_units"], 12);
}

#[test]
fn edits_override_cell_text_and_can_create_or_clear_duplicates() {
    let csv = table(&[["SKU-1", "1", "1"], ["SKU-2", "1", "1"]]);
    let steps = recipe(BINDINGS, json!([strip("SKU-"), multiply(), dedupe()]));

    let collided = processed(&csv, &steps, r#"{"3":{"sku":" 1 "}}"#);
    assert_eq!(reasons(&collided, 2), ["duplicate SKU 1 (rows 2, 3)"]);
    assert_eq!(row(&collided, 3)["original"]["sku"], " 1 ");
    assert_eq!(collided["edited"], json!([3]));

    let edited = processed(
        &csv,
        &steps,
        r#"{"2":{"sku":"SKU-9","cases":"4","units_per_case":"5"}}"#,
    );
    assert_eq!(
        row(&edited, 2)["original"],
        json!({ "sku": "SKU-9", "cases": "4", "units_per_case": "5" })
    );
    assert_eq!(edited["total_units"], 21);
}

#[test]
fn edited_lists_rows_with_edited_cells_in_ascending_order() {
    let csv = table(&[["A", "1", "1"], ["B", "1", "1"], ["C", "1", "1"]]);
    let result = processed(
        &csv,
        &multiply_only(),
        r#"{"4":{"cases":"2"},"2":{},"3":{"sku":"B"}}"#,
    );
    assert_eq!(result["edited"], json!([3, 4]));
}

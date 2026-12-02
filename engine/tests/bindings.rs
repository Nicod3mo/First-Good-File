//! Binding any three CSV headers to SKU, cases and units per case.

mod common;

use common::*;
use serde_json::{Value, json};

/// The demo rows under different, reordered headers.
const RENAMED: &str = "Qty,Notes,Product Ref,Units Each\n\
2,a,SKU-1001,6\n\
3,b,SKU-1002,4\n\
1,c,SKU-1003,8\n\
5,d,SKU-2001,6\n\
2,e,2001,6\n\
4,f,SKU-3001,\n";

#[test]
fn any_three_headers_can_be_bound() {
    let steps = recipe(["Product Ref", "Qty", "Units Each"], demo_steps());
    let result = processed(RENAMED, &steps, "{}");
    assert_eq!(result["accepted"], 3);
    assert_eq!(result["rejected"], 3);
    assert_eq!(result["total_units"], 32);
    assert_eq!(row_numbers(&result), [5, 6, 7, 2, 3, 4]);
    assert_eq!(reasons(&result, 5), ["duplicate SKU 2001 (rows 5, 6)"]);
    assert_eq!(reasons(&result, 6), ["duplicate SKU 2001 (rows 5, 6)"]);
    assert_eq!(reasons(&result, 7), ["units per case is missing"]);
    assert_eq!(
        result["bindings"],
        json!({ "sku": "Product Ref", "cases": "Qty", "units_per_case": "Units Each" })
    );

    let edited = processed(RENAMED, &steps, r#"{"2":{"cases":"3"}}"#);
    assert_eq!(edited["total_units"], 38);
}

#[test]
fn headers_with_spaces_punctuation_and_other_scripts_bind_exactly() {
    let csv = "Código artículo,Cajas (nº),Unidades / caja,倉庫\nSKU-1,2,6,東\nSKU-2,1,5,西\n";
    let steps = recipe(
        ["Código artículo", "Cajas (nº)", "Unidades / caja"],
        demo_steps(),
    );
    let result = processed(csv, &steps, "");
    assert_eq!(result["accepted"], 2);
    assert_eq!(result["total_units"], 17);
}

#[test]
fn binding_other_columns_changes_what_is_judged() {
    // Description instead of Item Code: the two granola rows differ, so no duplicates.
    let by_description = recipe(["Description", "Cases", "Pack Size"], demo_steps());
    let result = processed(STOCK_CSV, &by_description, "");
    assert_eq!(result["accepted"], 5);
    assert_eq!(result["total_units"], 12 + 12 + 8 + 30 + 12);
    assert_eq!(normalized_sku(&result, 6), "Granola 500g (re-listed)");

    // Swapping cases and pack size: row 7 now lacks its case count instead.
    let swapped = recipe(["Item Code", "Pack Size", "Cases"], demo_steps());
    let result = processed(STOCK_CSV, &swapped, "");
    assert_eq!(
        reasons(&result, 7),
        ["cases must be a whole number of 0 or more"]
    );
    assert_eq!(result["total_units"], 32);
}

#[test]
fn a_binding_to_a_header_the_csv_lacks_is_unknown_header() {
    let steps = recipe(["SKU", "Cases", "Pack Size"], demo_steps());
    let result = process(STOCK_CSV, &steps, "{}");
    assert_error(
        &result,
        "unknown_header",
        "binding sku names \"SKU\", which is not a header in this CSV",
    );
    assert_error(&result, "unknown_header", "\"Item Code\", \"Description\"");
}

#[test]
fn header_names_must_match_exactly() {
    for name in ["item code", "Item Code ", " Item Code", "ItemCode"] {
        let steps = recipe([name, "Cases", "Pack Size"], demo_steps());
        assert_error(
            &process(STOCK_CSV, &steps, ""),
            "unknown_header",
            "binding sku",
        );
    }
}

#[test]
fn a_header_that_heads_two_columns_cannot_be_bound_but_may_be_present() {
    let csv = "SKU,Qty,Qty,Pack,Cases\nA,1,2,3,4\n";
    let ambiguous = recipe(["SKU", "Qty", "Pack"], json!([multiply()]));
    assert_error(
        &process(csv, &ambiguous, ""),
        "unknown_header",
        "binding cases names \"Qty\", which heads more than one column (columns 2 and 3)",
    );
    let unambiguous = recipe(["SKU", "Cases", "Pack"], json!([multiply()]));
    let result = processed(csv, &unambiguous, "");
    assert_eq!(result["total_units"], 12);
}

#[test]
fn bindings_must_name_three_different_non_empty_headers() {
    let cases = [
        (
            json!({ "sku": "Cases", "cases": "Cases", "units_per_case": "Pack Size" }),
            "bindings must name three different headers; \"Cases\" is bound more than once",
        ),
        (
            json!({ "sku": "Item Code", "cases": "Pack Size", "units_per_case": "Pack Size" }),
            "\"Pack Size\" is bound more than once",
        ),
        (
            json!({ "sku": "", "cases": "Cases", "units_per_case": "Pack Size" }),
            "binding sku is empty",
        ),
        (
            json!({ "sku": "Item Code", "cases": "  ", "units_per_case": "Pack Size" }),
            "binding cases is empty",
        ),
        (
            json!({ "sku": "Item Code", "cases": "Cases", "units_per_case": "x".repeat(129) }),
            "binding units_per_case is longer than 128 characters",
        ),
        (
            json!({ "sku": "Item Code", "cases": "Cases" }),
            "missing field `units_per_case`",
        ),
        (
            json!({ "sku": "Item Code", "cases": "Cases", "units_per_case": "Pack Size", "warehouse": "Warehouse" }),
            "unknown field `warehouse`",
        ),
        (
            json!({ "sku": "Item Code", "cases": 3, "units_per_case": "Pack Size" }),
            "invalid type: integer `3`",
        ),
    ];
    for (bindings, fragment) in cases {
        let mut document: Value = serde_json::from_str(DEMO_RECIPE).expect("demo recipe");
        document["bindings"] = bindings;
        assert_error(
            &process(STOCK_CSV, &document.to_string(), ""),
            "invalid_recipe",
            fragment,
        );
    }
}

#[test]
fn a_128_character_header_can_be_bound() {
    let long = "h".repeat(128);
    let csv = format!("{long},Cases,Pack\nA,1,2\n");
    let result = processed(
        &csv,
        &recipe([&long, "Cases", "Pack"], json!([multiply()])),
        "",
    );
    assert_eq!(result["total_units"], 2);
}

fn suggested(headers: &str) -> Value {
    let result = inspect(&format!("{headers}\n"));
    assert_eq!(result["ok"], true, "{result}");
    result["suggested"].clone()
}

#[test]
fn inspect_suggests_bindings_for_common_header_names() {
    let cases = [
        (
            "Item Code,Description,Cases,Pack Size,Warehouse",
            json!({ "sku": "Item Code", "cases": "Cases", "units_per_case": "Pack Size" }),
        ),
        (
            "SKU,Case Count,Units Per Case",
            json!({ "sku": "SKU", "cases": "Case Count", "units_per_case": "Units Per Case" }),
        ),
        (
            "Units per case,Cases,sku",
            json!({ "sku": "sku", "cases": "Cases", "units_per_case": "Units per case" }),
        ),
        (
            "Product Code,Description,Qty,Pack",
            json!({ "sku": "Product Code", "cases": "Qty", "units_per_case": "Pack" }),
        ),
        (
            "item_no,cartons,units_per_carton",
            json!({ "sku": "item_no", "cases": "cartons", "units_per_case": "units_per_carton" }),
        ),
        (
            "Supplier SKU,No. of cases,Case pack (units)",
            json!({ "sku": "Supplier SKU", "cases": "No. of cases", "units_per_case": "Case pack (units)" }),
        ),
        (
            "a,b,c",
            json!({ "sku": null, "cases": null, "units_per_case": null }),
        ),
        (
            "SKU,SKU,Cases,Pack",
            json!({ "sku": null, "cases": "Cases", "units_per_case": "Pack" }),
        ),
    ];
    for (headers, expected) in cases {
        assert_eq!(suggested(headers), expected, "headers {headers:?}");
    }
}

#[test]
fn inspect_returns_headers_verbatim_and_counts_data_rows() {
    let result = inspect(" Item Code ,Cases,,Pack Size\nA,1,,2\nB,3,,4\n");
    assert_eq!(
        result,
        json!({
            "ok": true,
            "headers": [" Item Code ", "Cases", "", "Pack Size"],
            "rows": 2,
            "blank_rows": 0,
            "delimiter": ",",
            "suggested": { "sku": " Item Code ", "cases": "Cases", "units_per_case": "Pack Size" },
        })
    );
    assert_eq!(inspect("Item Code,Cases,Pack Size\n")["rows"], 0);
    assert_eq!(
        inspect(RENAMED)["headers"],
        json!(["Qty", "Notes", "Product Ref", "Units Each"])
    );
}

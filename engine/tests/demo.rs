//! The seeded demo: six rows, three accepted (32 units), three traceable
//! rejections, before and after a recipe round trip, and the row-2 edit.

mod common;

use std::path::Path;

use common::*;
use first_good_file_engine::Recipe;
use serde_json::{Value, json};

fn assert_demo_outcome(result: &Value) {
    assert_eq!(result["ok"], true);
    assert_eq!(result["accepted"], 3);
    assert_eq!(result["rejected"], 3);
    assert_eq!(result["total_units"], 32);
    assert_eq!(result["total_units_overflow"], false);
    assert_eq!(result["order"], "rejected_first");
    assert_eq!(row_numbers(result), [5, 6, 7, 2, 3, 4]);
    for number in [2, 3, 4] {
        assert_eq!(disposition(result, number), "accepted");
        assert!(reasons(result, number).is_empty());
    }
    for number in [5, 6, 7] {
        assert_eq!(disposition(result, number), "rejected");
    }
    assert_eq!(reasons(result, 5), ["duplicate SKU 2001 (rows 5, 6)"]);
    assert_eq!(reasons(result, 6), ["duplicate SKU 2001 (rows 5, 6)"]);
    assert_eq!(reasons(result, 7), ["units per case is missing"]);
}

#[test]
fn demo_yields_three_accepted_rows_32_units_and_three_traceable_rejections() {
    let result = processed(STOCK_CSV, DEMO_RECIPE, "{}");
    assert_demo_outcome(&result);
    assert_eq!(
        result["headers"],
        json!([
            "Item Code",
            "Description",
            "Cases",
            "Pack Size",
            "Warehouse"
        ])
    );
    assert_eq!(
        result["bindings"],
        json!({ "sku": "Item Code", "cases": "Cases", "units_per_case": "Pack Size" })
    );
    assert_eq!(result["edited"], json!([]));
}

#[test]
fn demo_rows_show_original_and_normalized_values_with_row_numbers() {
    let result = processed(STOCK_CSV, DEMO_RECIPE, "");
    let expected = [
        json!({"row":2,"disposition":"accepted","original":{"sku":"SKU-1001","cases":"2","units_per_case":"6"},"normalized":{"sku":"1001","cases":2,"units_per_case":6,"units":12},"reasons":[]}),
        json!({"row":3,"disposition":"accepted","original":{"sku":"SKU-1002","cases":"3","units_per_case":"4"},"normalized":{"sku":"1002","cases":3,"units_per_case":4,"units":12},"reasons":[]}),
        json!({"row":4,"disposition":"accepted","original":{"sku":"SKU-1003","cases":"1","units_per_case":"8"},"normalized":{"sku":"1003","cases":1,"units_per_case":8,"units":8},"reasons":[]}),
        json!({"row":5,"disposition":"rejected","original":{"sku":"SKU-2001","cases":"5","units_per_case":"6"},"normalized":{"sku":"2001","cases":5,"units_per_case":6,"units":30},"reasons":["duplicate SKU 2001 (rows 5, 6)"]}),
        json!({"row":6,"disposition":"rejected","original":{"sku":"2001","cases":"2","units_per_case":"6"},"normalized":{"sku":"2001","cases":2,"units_per_case":6,"units":12},"reasons":["duplicate SKU 2001 (rows 5, 6)"]}),
        json!({"row":7,"disposition":"rejected","original":{"sku":"SKU-3001","cases":"4","units_per_case":""},"normalized":{"sku":"3001","cases":4,"units_per_case":null,"units":null},"reasons":["units per case is missing"]}),
    ];
    for row_value in &expected {
        let number = row_value["row"].as_u64().expect("row number");
        assert_eq!(row(&result, number), row_value);
    }
}

#[test]
fn demo_survives_recipe_export_and_reimport() {
    let before = first_good_file_engine::process(STOCK_CSV, DEMO_RECIPE, "{}");

    // The page downloads the recipe as JSON and the analyst uploads it again.
    let downloaded: Value = serde_json::from_str(DEMO_RECIPE).expect("demo recipe is JSON");
    for file in [
        serde_json::to_string_pretty(&downloaded).expect("pretty"),
        serde_json::to_string(&downloaded).expect("compact"),
    ] {
        let after = first_good_file_engine::process(STOCK_CSV, &file, "{}");
        assert_eq!(after, before);
        assert_demo_outcome(&parse(&after));
    }

    // The engine's own serialization reads back to the same recipe and result.
    let recipe = Recipe::from_json(DEMO_RECIPE).expect("demo recipe is valid");
    let exported = recipe.to_json();
    assert_eq!(Recipe::from_json(&exported).expect("re-import"), recipe);
    assert_eq!(
        serde_json::from_str::<Value>(&exported).expect("JSON"),
        downloaded
    );
    let after = first_good_file_engine::process(STOCK_CSV, &exported, "{}");
    assert_eq!(after, before);
    assert_demo_outcome(&parse(&after));
}

#[test]
fn editing_the_first_case_count_to_3_yields_38_units() {
    let result = processed(STOCK_CSV, DEMO_RECIPE, r#"{"2":{"cases":"3"}}"#);
    assert_eq!(result["total_units"], 38);
    assert_eq!(result["accepted"], 3);
    assert_eq!(result["rejected"], 3);
    assert_eq!(result["edited"], json!([2]));
    assert_eq!(disposition(&result, 2), "accepted");
    assert_eq!(row(&result, 2)["original"]["cases"], "3");
    assert_eq!(
        row(&result, 2)["normalized"],
        json!({ "sku": "1001", "cases": 3, "units_per_case": 6, "units": 18 })
    );
    assert_eq!(row_numbers(&result), [5, 6, 7, 2, 3, 4]);
    // The file itself is never changed.
    assert!(STOCK_CSV.contains("SKU-1001,Oat milk 1L,2,6,North"));
}

#[test]
fn the_edit_still_yields_38_units_after_a_recipe_round_trip() {
    let exported = Recipe::from_json(DEMO_RECIPE)
        .expect("demo recipe")
        .to_json();
    let result = processed(STOCK_CSV, &exported, r#"{"2":{"cases":"3"}}"#);
    assert_eq!(result["total_units"], 38);
}

#[test]
fn filling_the_missing_pack_size_moves_row_7_to_accepted() {
    let result = processed(STOCK_CSV, DEMO_RECIPE, r#"{"7":{"units_per_case":"12"}}"#);
    assert_eq!(disposition(&result, 7), "accepted");
    assert_eq!(row(&result, 7)["normalized"]["units"], 48);
    assert_eq!(result["accepted"], 4);
    assert_eq!(result["rejected"], 2);
    assert_eq!(result["total_units"], 32 + 48);
    assert_eq!(row_numbers(&result), [5, 6, 2, 3, 4, 7]);
}

#[test]
fn renaming_one_duplicate_sku_accepts_both_rows() {
    let result = processed(STOCK_CSV, DEMO_RECIPE, r#"{"6":{"sku":"2002"}}"#);
    assert_eq!(disposition(&result, 5), "accepted");
    assert_eq!(disposition(&result, 6), "accepted");
    assert_eq!(result["total_units"], 32 + 30 + 12);
    assert_eq!(result["rejected"], 1);
    assert_eq!(row_numbers(&result), [7, 2, 3, 4, 5, 6]);
}

#[test]
fn show_rejected_rows_last() {
    let mut recipe: Value = serde_json::from_str(DEMO_RECIPE).expect("demo recipe");
    recipe["instructions"][3] = json!("show rejected rows last");
    recipe["steps"][3] = order("last");
    let result = processed(STOCK_CSV, &recipe.to_string(), "{}");
    assert_eq!(result["order"], "rejected_last");
    assert_eq!(row_numbers(&result), [2, 3, 4, 5, 6, 7]);
    assert_eq!(result["total_units"], 32);
}

#[test]
fn inspect_reads_the_demo_headers_and_suggests_the_default_bindings() {
    assert_eq!(
        inspect(STOCK_CSV),
        json!({
            "ok": true,
            "headers": ["Item Code", "Description", "Cases", "Pack Size", "Warehouse"],
            "rows": 6,
            "blank_rows": 0,
            "delimiter": ",",
            "suggested": { "sku": "Item Code", "cases": "Cases", "units_per_case": "Pack Size" },
        })
    );
}

#[test]
fn demo_copies_match_the_repository_demo_when_present() {
    let demo = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("..")
        .join("demo");
    match std::fs::read(demo.join("stock.csv")) {
        Ok(bytes) => assert_eq!(
            bytes,
            STOCK_CSV.as_bytes(),
            "engine/tests/data/stock.csv must stay byte-identical to demo/stock.csv"
        ),
        Err(_) => eprintln!("demo/stock.csv not found; engine built on its own"),
    }
    if let Ok(text) = std::fs::read_to_string(demo.join("recipe.json")) {
        let repository: Value = serde_json::from_str(&text).expect("demo/recipe.json is JSON");
        let copy: Value = serde_json::from_str(DEMO_RECIPE).expect("copy is JSON");
        assert_eq!(repository, copy, "engine/tests/data/recipe.json drifted");
    }
}

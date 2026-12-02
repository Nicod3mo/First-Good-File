//! Randomized checks with fixed seeds: arbitrary text always comes back as a
//! JSON envelope, and well-formed tables always satisfy the engine invariants.

mod common;

use std::collections::BTreeMap;

use common::*;
use first_good_file_engine::limits::MAX_WHOLE_NUMBER;
use serde_json::{Value, json};

/// xorshift64*: small, deterministic and dependency-free.
struct Rng(u64);

impl Rng {
    fn next(&mut self) -> u64 {
        let mut x = self.0;
        x ^= x >> 12;
        x ^= x << 25;
        x ^= x >> 27;
        self.0 = x;
        x.wrapping_mul(0x2545_F491_4F6C_DD1D)
    }

    fn below(&mut self, bound: usize) -> usize {
        usize::try_from(self.next() % u64::try_from(bound).expect("bound")).expect("index")
    }

    fn pick<'a, T>(&mut self, items: &'a [T]) -> &'a T {
        &items[self.below(items.len())]
    }
}

const FRAGMENTS: &[&str] = &[
    "S",
    "K",
    "U",
    "-",
    "1",
    "2",
    "0",
    "9",
    ",",
    "\"",
    "\n",
    "\r",
    " ",
    "\t",
    ".",
    "+",
    "é",
    "\u{feff}",
    "\u{0}",
    "{",
    "}",
    ":",
    "[",
    "]",
    "Item Code",
    "Cases",
    "Pack Size",
    "SKU-",
    "18446744073709551615",
    "4294967296",
];

fn noise(rng: &mut Rng, max: usize) -> String {
    let length = rng.below(max + 1);
    (0..length).map(|_| *rng.pick(FRAGMENTS)).collect()
}

/// Truncates, deletes one character or inserts a fragment at a random place.
fn mutate(text: &str, rng: &mut Rng) -> String {
    let chars: Vec<char> = text.chars().collect();
    let (head, tail) = chars.split_at(rng.below(chars.len() + 1));
    let mut mutated: String = head.iter().collect();
    match rng.below(3) {
        0 => {}
        1 => mutated.extend(tail.iter().skip(1)),
        _ => {
            let fragment = rng.pick(FRAGMENTS);
            mutated.push_str(fragment);
            mutated.extend(tail);
        }
    }
    mutated
}

fn assert_envelope(output: &str) {
    let value = parse(output);
    match value["ok"].as_bool() {
        Some(true) => {}
        Some(false) => {
            failure(&value);
        }
        None => panic!("no ok flag: {output}"),
    }
}

#[test]
fn arbitrary_text_always_comes_back_as_an_envelope() {
    let mut rng = Rng(0x9E37_79B9_7F4A_7C15);
    let header = "Item Code,Description,Cases,Pack Size,Warehouse\n";
    for round in 0..2_000 {
        let body = noise(&mut rng, 80);
        let csv = if round % 2 == 0 {
            format!("{header}{body}")
        } else {
            body
        };
        let recipe_text = if round % 3 == 0 {
            DEMO_RECIPE.to_owned()
        } else {
            mutate(DEMO_RECIPE, &mut rng)
        };
        let edits = match round % 4 {
            0 => String::new(),
            1 => json!({ "2": { "cases": noise(&mut rng, 6) } }).to_string(),
            2 => noise(&mut rng, 20),
            _ => mutate(r#"{"2":{"sku":"2001","cases":"3"}}"#, &mut rng),
        };
        assert_envelope(&first_good_file_engine::inspect(&csv));
        assert_envelope(&first_good_file_engine::process(&csv, &recipe_text, &edits));
        for which in ["accepted", "rejected", "neither"] {
            assert_envelope(&first_good_file_engine::export_csv(
                &csv,
                &recipe_text,
                &edits,
                which,
            ));
        }
    }
}

const CELLS: &[&str] = &[
    "SKU-1001",
    "SKU-1002",
    "1001",
    "2001",
    "SKU-2001",
    " SKU-7 ",
    "sku-1",
    "",
    " ",
    "0",
    "1",
    "2",
    "6",
    "12",
    "-1",
    "2.5",
    "+3",
    "1e3",
    "x,y",
    "\"q\"",
    "line\nbreak",
    "18446744073709551615",
    "4294967296",
    "9223372036854775808",
    "SKU-",
];

fn expected_sku(original: &str) -> &str {
    let trimmed = original.trim();
    trimmed.strip_prefix("SKU-").map_or(trimmed, str::trim)
}

fn check_invariants(result: &Value, count: usize, placement: &str) {
    let rows = result["rows"].as_array().expect("rows");
    assert_eq!(rows.len(), count);
    let accepted = result["accepted"].as_u64().expect("accepted");
    let rejected = result["rejected"].as_u64().expect("rejected");
    assert_eq!(accepted + rejected, u64::try_from(count).expect("count"));

    // Rows form two contiguous groups, each in ascending row order.
    let first_group = if placement == "first" {
        "rejected"
    } else {
        "accepted"
    };
    let dispositions: Vec<&str> = rows
        .iter()
        .map(|row| row["disposition"].as_str().expect("disposition"))
        .collect();
    let boundary = dispositions
        .iter()
        .position(|disposition| *disposition != first_group)
        .unwrap_or(count);
    assert!(dispositions[boundary..].iter().all(|d| *d != first_group));
    let numbers: Vec<u64> = rows
        .iter()
        .map(|row| row["row"].as_u64().expect("row"))
        .collect();
    assert!(numbers[..boundary].windows(2).all(|pair| pair[0] < pair[1]));
    assert!(numbers[boundary..].windows(2).all(|pair| pair[0] < pair[1]));
    let mut sorted = numbers.clone();
    sorted.sort_unstable();
    let last = u64::try_from(count).expect("count") + 2;
    assert_eq!(sorted, (2..last).collect::<Vec<_>>());

    let mut total: u128 = 0;
    for row in rows {
        let normalized = &row["normalized"];
        let sku = normalized["sku"].as_str().expect("sku");
        assert_eq!(
            sku,
            expected_sku(row["original"]["sku"].as_str().expect("original sku"))
        );
        let reasons = row["reasons"].as_array().expect("reasons");
        if row["disposition"] == "accepted" {
            assert!(reasons.is_empty());
            assert!(!sku.is_empty());
            let cases = normalized["cases"].as_u64().expect("accepted cases");
            let pack = normalized["units_per_case"]
                .as_u64()
                .expect("accepted pack");
            let units = normalized["units"].as_u64().expect("accepted units");
            assert!(pack >= 1);
            assert!(units <= MAX_WHOLE_NUMBER);
            assert_eq!(u128::from(units), u128::from(cases) * u128::from(pack));
            total += u128::from(units);
        } else {
            assert_eq!(row["disposition"], "rejected");
            assert!(!reasons.is_empty());
        }
    }
    match u64::try_from(total) {
        Ok(sum) if sum <= MAX_WHOLE_NUMBER => {
            assert_eq!(result["total_units"], sum);
            assert_eq!(result["total_units_overflow"], false);
        }
        _ => {
            assert_eq!(result["total_units"], Value::Null);
            assert_eq!(result["total_units_overflow"], true);
        }
    }

    // Every row sharing a non-empty normalized SKU fails as a duplicate.
    let mut groups: BTreeMap<&str, Vec<&Value>> = BTreeMap::new();
    for row in rows {
        let sku = row["normalized"]["sku"].as_str().expect("sku");
        if !sku.is_empty() {
            groups.entry(sku).or_default().push(row);
        }
    }
    for (sku, group) in groups {
        let marker = format!("duplicate SKU {sku} (rows ");
        for row in &group {
            let flagged = row["reasons"]
                .as_array()
                .expect("reasons")
                .iter()
                .any(|reason| reason.as_str().expect("reason").starts_with(&marker));
            assert_eq!(flagged, group.len() > 1, "{row}");
        }
    }
}

#[test]
fn well_formed_tables_satisfy_the_invariants() {
    let mut rng = Rng(0xD1B5_4A32_D192_ED03);
    let headers = [
        "Item Code",
        "Description",
        "Cases",
        "Pack Size",
        "Warehouse",
    ];
    for round in 0..400 {
        let count = rng.below(25);
        let rows: Vec<Vec<&str>> = (0..count)
            .map(|_| (0..5).map(|_| *rng.pick(CELLS)).collect())
            .collect();
        let csv = csv_text(&headers, &rows);
        let placement = ["first", "last"][round % 2];
        let mut document: Value = serde_json::from_str(DEMO_RECIPE).expect("demo recipe");
        document["steps"][3] = order(placement);
        let recipe_text = document.to_string();
        let mut edits = serde_json::Map::new();
        if count > 0 && round % 3 == 0 {
            let target = 2 + rng.below(count);
            let field = *rng.pick(&["sku", "cases", "units_per_case"]);
            edits.insert(target.to_string(), json!({ field: *rng.pick(CELLS) }));
        }
        let edits_text = Value::Object(edits).to_string();

        let result = processed(&csv, &recipe_text, &edits_text);
        check_invariants(&result, count, placement);

        let accepted = records(&exported(&csv, &recipe_text, &edits_text, "accepted"));
        let rejected = records(&exported(&csv, &recipe_text, &edits_text, "rejected"));
        assert_eq!(json!(accepted.len()), result["accepted"]);
        assert_eq!(json!(rejected.len()), result["rejected"]);
        for record in &rejected {
            let number: u64 = record[0].parse().expect("row number");
            assert_eq!(record[1], row(&result, number)["original"]["sku"]);
            assert_eq!(record[4], reasons(&result, number).join("; "));
        }
        for record in &accepted {
            let units: Option<u64> = record[3].parse().ok();
            assert!(units.is_some(), "accepted rows carry units: {record:?}");
        }
    }
}

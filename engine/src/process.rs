//! Judging rows: normalize the bound cells, validate them, multiply, reject
//! duplicate SKUs and order the result.
//!
//! Steps are applied by kind, not by position: every `strip_prefix` runs in
//! recipe order on the SKU, validation always runs, and duplicates are found
//! on the normalized SKUs of all rows, so "all matching duplicate rows fail
//! after normalization" holds whatever order the steps are written in.

use std::collections::BTreeMap;

use csv::StringRecord;
use serde::Serialize;

use crate::edits::Edits;
use crate::formula::formula_start;
use crate::limits::{MAX_LISTED_DUPLICATE_ROWS, MAX_WHOLE_NUMBER};
use crate::recipe::{Columns, Placement, Step};
use crate::table::{Table, cells};

pub(crate) const SKU_MISSING: &str = "SKU is missing";
pub(crate) const CASES_INVALID: &str = "cases must be a whole number of 0 or more";
pub(crate) const CASES_TOO_LARGE: &str = "cases is too large";
pub(crate) const UNITS_PER_CASE_MISSING: &str = "units per case is missing";
pub(crate) const UNITS_PER_CASE_INVALID: &str =
    "units per case must be a whole number of 1 or more";
pub(crate) const UNITS_PER_CASE_TOO_LARGE: &str = "units per case is too large";
pub(crate) const UNITS_OVERFLOW: &str = "units overflow";

/// The text of a row's three bound cells, after edits.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub(crate) struct CellText {
    pub(crate) sku: String,
    pub(crate) cases: String,
    pub(crate) units_per_case: String,
}

/// The normalized values; numbers are `None` (JSON `null`) when invalid.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub(crate) struct Normalized {
    pub(crate) sku: String,
    pub(crate) cases: Option<u64>,
    pub(crate) units_per_case: Option<u64>,
    pub(crate) units: Option<u64>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum Disposition {
    Accepted,
    Rejected,
}

/// One judged row. Accepted means no reasons.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub(crate) struct JudgedRow {
    /// Spreadsheet row number: the header is row 1, data starts at row 2.
    pub(crate) row: usize,
    pub(crate) disposition: Disposition,
    pub(crate) original: CellText,
    pub(crate) normalized: Normalized,
    pub(crate) reasons: Vec<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub(crate) enum RowOrder {
    RejectedFirst,
    RejectedLast,
    File,
}

/// Every row judged, plus the totals.
#[derive(Debug, Clone)]
pub(crate) struct Judgement {
    /// In display order: by the `order` step, otherwise file order.
    pub(crate) rows: Vec<JudgedRow>,
    pub(crate) accepted: usize,
    pub(crate) rejected: usize,
    /// Checked sum of accepted units; `None` without a `multiply` step or
    /// when the sum is above `MAX_WHOLE_NUMBER` (`total_units_overflow`).
    pub(crate) total_units: Option<u64>,
    pub(crate) total_units_overflow: bool,
    pub(crate) order: RowOrder,
    pub(crate) edited: Vec<usize>,
}

/// What the recipe's steps ask for, gathered by kind.
struct Plan<'a> {
    prefixes: Vec<&'a str>,
    multiply: bool,
    reject_duplicates: bool,
    order: RowOrder,
}

impl<'a> Plan<'a> {
    fn new(steps: &'a [Step]) -> Self {
        let mut plan = Plan {
            prefixes: Vec::new(),
            multiply: false,
            reject_duplicates: false,
            order: RowOrder::File,
        };
        for step in steps {
            match step {
                Step::StripPrefix { prefix } => plan.prefixes.push(prefix),
                Step::Multiply => plan.multiply = true,
                Step::RejectDuplicates => plan.reject_duplicates = true,
                Step::Order {
                    rejected: Placement::First,
                } => plan.order = RowOrder::RejectedFirst,
                Step::Order {
                    rejected: Placement::Last,
                } => plan.order = RowOrder::RejectedLast,
            }
        }
        plan
    }
}

/// Judges every data row of `table`.
pub(crate) fn judge(table: &Table, columns: Columns, steps: &[Step], edits: &Edits) -> Judgement {
    let plan = Plan::new(steps);
    let width = table.width();
    let mut rows: Vec<JudgedRow> = table
        .rows()
        .iter()
        .map(|data| {
            let text = cell_text(&data.cells, columns, edits, data.number);
            let mut judged = judge_row(data.number, text, &plan);
            // An edit means the analyst has checked the row's values against
            // the misaligned cells, so only unedited rows are held to the shape.
            let shape = if edits.get(data.number).is_some() {
                None
            } else {
                shape_reason(&data.cells, width)
            };
            if let Some(reason) = shape {
                judged.reasons.insert(0, reason);
                judged.disposition = Disposition::Rejected;
            }
            judged
        })
        .collect();
    if plan.reject_duplicates {
        mark_duplicates(&mut rows);
    }
    for row in &mut rows {
        row.disposition = disposition(&row.reasons);
    }

    let accepted = rows
        .iter()
        .filter(|row| row.disposition == Disposition::Accepted)
        .count();
    let rejected = rows.len().saturating_sub(accepted);
    let total = plan.multiply.then(|| {
        rows.iter()
            .filter(|row| row.disposition == Disposition::Accepted)
            .try_fold(0_u64, |sum, row| {
                sum.checked_add(row.normalized.units.unwrap_or(0))
                    .filter(|sum| *sum <= MAX_WHOLE_NUMBER)
            })
    });
    let (total_units, total_units_overflow) = match total {
        None => (None, false),
        Some(Some(sum)) => (Some(sum), false),
        Some(None) => (None, true),
    };

    // Stable sorts: rows keep file order within each disposition.
    match plan.order {
        RowOrder::RejectedFirst => {
            rows.sort_by_key(|row| row.disposition == Disposition::Accepted);
        }
        RowOrder::RejectedLast => {
            rows.sort_by_key(|row| row.disposition == Disposition::Rejected);
        }
        RowOrder::File => {}
    }

    Judgement {
        rows,
        accepted,
        rejected,
        total_units,
        total_units_overflow,
        order: plan.order,
        edited: edits.edited_rows(),
    }
}

/// A row with fewer cells than the header, or with text beyond the last
/// column, does not line up with the headers (a missing cell or an unquoted
/// separator), so its values cannot be trusted. Extra cells that are blank,
/// such as a trailing separator, are harmless.
fn shape_reason(record: &StringRecord, width: usize) -> Option<String> {
    let count = record.len();
    let misaligned = count < width
        || record
            .iter()
            .skip(width)
            .any(|cell| !cell.trim().is_empty());
    misaligned.then(|| {
        format!(
            "the row has {} but the header row has {}",
            cells(count),
            cells(width)
        )
    })
}

fn cell_text(record: &StringRecord, columns: Columns, edits: &Edits, row: usize) -> CellText {
    let edit = edits.get(row);
    let cell = |edited: Option<&String>, column: usize| match edited {
        Some(text) => text.clone(),
        None => record.get(column).unwrap_or_default().to_owned(),
    };
    CellText {
        sku: cell(edit.and_then(|edit| edit.sku.as_ref()), columns.sku),
        cases: cell(edit.and_then(|edit| edit.cases.as_ref()), columns.cases),
        units_per_case: cell(
            edit.and_then(|edit| edit.units_per_case.as_ref()),
            columns.units_per_case,
        ),
    }
}

fn judge_row(row: usize, original: CellText, plan: &Plan<'_>) -> JudgedRow {
    let mut reasons = Vec::new();

    let sku = normalize_sku(&original.sku, &plan.prefixes);
    if sku.is_empty() {
        reasons.push(SKU_MISSING.to_owned());
    } else if let Some(first) = formula_start(&sku) {
        // Accepted SKUs go into the feed exactly as they are, so a SKU that a
        // spreadsheet would run as a formula is rejected instead of rewritten.
        reasons.push(format!(
            "SKU starts with \"{first}\", which spreadsheets run as a formula"
        ));
    }

    let cases = match parse_whole(&original.cases) {
        Whole::Number(value) => Some(value),
        Whole::Missing | Whole::Malformed => {
            reasons.push(CASES_INVALID.to_owned());
            None
        }
        Whole::TooLarge => {
            reasons.push(CASES_TOO_LARGE.to_owned());
            None
        }
    };

    let units_per_case = match parse_whole(&original.units_per_case) {
        Whole::Missing => {
            reasons.push(UNITS_PER_CASE_MISSING.to_owned());
            None
        }
        Whole::Number(0) | Whole::Malformed => {
            reasons.push(UNITS_PER_CASE_INVALID.to_owned());
            None
        }
        Whole::Number(value) => Some(value),
        Whole::TooLarge => {
            reasons.push(UNITS_PER_CASE_TOO_LARGE.to_owned());
            None
        }
    };

    let units = match (plan.multiply, cases, units_per_case) {
        (true, Some(cases), Some(units_per_case)) => {
            let units = cases
                .checked_mul(units_per_case)
                .filter(|units| *units <= MAX_WHOLE_NUMBER);
            if units.is_none() {
                reasons.push(UNITS_OVERFLOW.to_owned());
            }
            units
        }
        _ => None,
    };

    JudgedRow {
        row,
        disposition: disposition(&reasons),
        original,
        normalized: Normalized {
            sku,
            cases,
            units_per_case,
            units,
        },
        reasons,
    }
}

fn disposition(reasons: &[String]) -> Disposition {
    if reasons.is_empty() {
        Disposition::Accepted
    } else {
        Disposition::Rejected
    }
}

/// Trims the SKU, then removes each prefix in turn where the SKU starts with
/// it (case-sensitive, at most once per step), trimming again after a strip.
fn normalize_sku(text: &str, prefixes: &[&str]) -> String {
    let mut sku = text.trim();
    for prefix in prefixes {
        if let Some(rest) = sku.strip_prefix(*prefix) {
            sku = rest.trim();
        }
    }
    sku.to_owned()
}

enum Whole {
    Missing,
    Malformed,
    TooLarge,
    Number(u64),
}

/// A whole number is ASCII digits only once surrounding whitespace is
/// trimmed: no sign, decimal point, exponent, separator or inner space.
fn parse_whole(text: &str) -> Whole {
    let digits = text.trim();
    if digits.is_empty() {
        Whole::Missing
    } else if !digits.bytes().all(|byte| byte.is_ascii_digit()) {
        Whole::Malformed
    } else {
        // The text is non-empty ASCII digits, so only size can fail here.
        digits
            .parse::<u64>()
            .ok()
            .filter(|value| *value <= MAX_WHOLE_NUMBER)
            .map_or(Whole::TooLarge, Whole::Number)
    }
}

/// Groups all rows by normalized SKU; every row of a group with two or more
/// rows gets "duplicate SKU <sku> (rows a, b, …)". Missing SKUs are already
/// rejected and are not grouped.
fn mark_duplicates(rows: &mut [JudgedRow]) {
    let mut groups: BTreeMap<&str, Vec<usize>> = BTreeMap::new();
    for (index, row) in rows.iter().enumerate() {
        if !row.normalized.sku.is_empty() {
            groups
                .entry(row.normalized.sku.as_str())
                .or_default()
                .push(index);
        }
    }
    let marks: Vec<(Vec<usize>, String)> = groups
        .into_iter()
        .filter(|(_, members)| members.len() > 1)
        .map(|(sku, members)| {
            let numbers: Vec<usize> = members
                .iter()
                .filter_map(|&index| rows.get(index).map(|row| row.row))
                .collect();
            let reason = duplicate_reason(sku, &numbers);
            (members, reason)
        })
        .collect();
    for (members, reason) in marks {
        for index in members {
            if let Some(row) = rows.get_mut(index) {
                row.reasons.push(reason.clone());
            }
        }
    }
}

fn duplicate_reason(sku: &str, rows: &[usize]) -> String {
    let listed = rows
        .iter()
        .take(MAX_LISTED_DUPLICATE_ROWS)
        .map(usize::to_string)
        .collect::<Vec<_>>()
        .join(", ");
    let hidden = rows.len().saturating_sub(MAX_LISTED_DUPLICATE_ROWS);
    if hidden > 0 {
        format!("duplicate SKU {sku} (rows {listed} and {hidden} more)")
    } else {
        format!("duplicate SKU {sku} (rows {listed})")
    }
}

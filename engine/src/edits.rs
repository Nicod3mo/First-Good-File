//! Cell edits: the analyst's replacement text for bound cells, by row number.
//!
//! Edits override the text the engine judges; the CSV itself never changes.

use std::collections::BTreeMap;

use serde::Deserialize;

use crate::error::{EngineError, ErrorCode};
use crate::limits::{MAX_CELL_CHARS, MAX_EDITS_BYTES};
use crate::table::Table;

/// Replacement text for some of one row's bound cells.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct RowEdit {
    #[serde(default)]
    pub(crate) sku: Option<String>,
    #[serde(default)]
    pub(crate) cases: Option<String>,
    #[serde(default)]
    pub(crate) units_per_case: Option<String>,
}

impl RowEdit {
    fn is_empty(&self) -> bool {
        self.sku.is_none() && self.cases.is_none() && self.units_per_case.is_none()
    }
}

/// Validated edits, keyed by spreadsheet row number.
#[derive(Debug, Clone, Default)]
pub(crate) struct Edits {
    rows: BTreeMap<usize, RowEdit>,
}

impl Edits {
    /// Parses `{"<row>":{"sku"|"cases"|"units_per_case":"text"}}` for the
    /// data rows of `table`. Empty text and `null` mean no edits.
    pub(crate) fn parse(text: &str, table: &Table) -> Result<Self, EngineError> {
        if text.len() > MAX_EDITS_BYTES {
            return Err(EngineError::new(
                ErrorCode::TooLarge,
                format!(
                    "the edits are {} bytes; the limit is {MAX_EDITS_BYTES} bytes",
                    text.len()
                ),
            ));
        }
        let text = text.trim();
        if text.is_empty() {
            return Ok(Self::default());
        }
        let parsed: Option<BTreeMap<String, RowEdit>> =
            serde_json::from_str(text).map_err(|error| {
                invalid(format!(
                    "edits must be a JSON object mapping row numbers to cell text: {error}"
                ))
            })?;

        let mut rows = BTreeMap::new();
        for (key, edit) in parsed.unwrap_or_default() {
            let row = row_number(&key)
                .ok_or_else(|| invalid(format!("edit key {key:?} is not a row number")))?;
            if !table.has_row(row) {
                return Err(invalid(match table.row_span() {
                    None => {
                        format!("there is an edit for row {row}, but the CSV has no data rows")
                    }
                    Some((first, last)) if row < first || row > last => format!(
                        "there is an edit for row {row}, but the data rows are {first} to {last}"
                    ),
                    Some(_) => format!("there is an edit for row {row}, but row {row} is blank"),
                }));
            }
            let fields = [
                ("sku", &edit.sku),
                ("cases", &edit.cases),
                ("units_per_case", &edit.units_per_case),
            ];
            for (field, value) in fields {
                let chars = value.as_deref().map_or(0, |text| text.chars().count());
                if chars > MAX_CELL_CHARS {
                    return Err(EngineError::new(
                        ErrorCode::TooLarge,
                        format!(
                            "the edit for row {row} {field} has {chars} characters; the limit is {MAX_CELL_CHARS} per cell"
                        ),
                    ));
                }
            }
            if !edit.is_empty() {
                rows.insert(row, edit);
            }
        }
        Ok(Self { rows })
    }

    /// The edit for spreadsheet row `row`, if any.
    pub(crate) fn get(&self, row: usize) -> Option<&RowEdit> {
        self.rows.get(&row)
    }

    /// Rows with at least one edited cell, ascending.
    pub(crate) fn edited_rows(&self) -> Vec<usize> {
        self.rows.keys().copied().collect()
    }
}

/// A row key is a plain decimal number: digits only, no sign, no leading zero.
fn row_number(key: &str) -> Option<usize> {
    let canonical = !key.is_empty()
        && key.bytes().all(|byte| byte.is_ascii_digit())
        && !(key.len() > 1 && key.starts_with('0'));
    if canonical { key.parse().ok() } else { None }
}

fn invalid(message: impl Into<String>) -> EngineError {
    EngineError::new(ErrorCode::InvalidEdits, message)
}

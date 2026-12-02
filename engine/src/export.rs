//! CSV exports of the judged rows, in file order whatever the display order.
//!
//! * `accepted.csv`: `sku,cases,units_per_case,units`, normalized values
//!   (`units` is empty when the recipe has no `multiply` step).
//! * `rejected.csv`: `row,sku,cases,units_per_case,reason`, the original cell
//!   text (after edits) and every reason joined with `"; "`.
//!
//! Records end with `\n`; fields are quoted only when they hold a comma,
//! quote or line break. Values are written as they are, never rewritten.

use csv::{Terminator, WriterBuilder};

use crate::error::{EngineError, ErrorCode};
use crate::process::{Disposition, JudgedRow};

/// Which rows to export.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum ExportKind {
    Accepted,
    Rejected,
}

impl ExportKind {
    pub(crate) fn parse(which: &str) -> Result<Self, EngineError> {
        match which {
            "accepted" => Ok(Self::Accepted),
            "rejected" => Ok(Self::Rejected),
            other => Err(EngineError::new(
                ErrorCode::InvalidRequest,
                format!("which must be \"accepted\" or \"rejected\", not {other:?}"),
            )),
        }
    }

    pub(crate) fn filename(self) -> &'static str {
        match self {
            Self::Accepted => "accepted.csv",
            Self::Rejected => "rejected.csv",
        }
    }

    fn disposition(self) -> Disposition {
        match self {
            Self::Accepted => Disposition::Accepted,
            Self::Rejected => Disposition::Rejected,
        }
    }
}

/// Renders the rows of one disposition as CSV text.
pub(crate) fn render(kind: ExportKind, rows: &[JudgedRow]) -> Result<String, EngineError> {
    let mut selected: Vec<&JudgedRow> = rows
        .iter()
        .filter(|row| row.disposition == kind.disposition())
        .collect();
    selected.sort_by_key(|row| row.row);

    let mut writer = WriterBuilder::new()
        .terminator(Terminator::Any(b'\n'))
        .from_writer(Vec::new());
    match kind {
        ExportKind::Accepted => {
            writer
                .write_record(["sku", "cases", "units_per_case", "units"])
                .map_err(|error| failed(&error))?;
            for row in selected {
                let values = &row.normalized;
                let cases = number(values.cases);
                let units_per_case = number(values.units_per_case);
                let units = number(values.units);
                writer
                    .write_record([
                        values.sku.as_str(),
                        cases.as_str(),
                        units_per_case.as_str(),
                        units.as_str(),
                    ])
                    .map_err(|error| failed(&error))?;
            }
        }
        ExportKind::Rejected => {
            writer
                .write_record(["row", "sku", "cases", "units_per_case", "reason"])
                .map_err(|error| failed(&error))?;
            for row in selected {
                let number = row.row.to_string();
                let reason = row.reasons.join("; ");
                writer
                    .write_record([
                        number.as_str(),
                        row.original.sku.as_str(),
                        row.original.cases.as_str(),
                        row.original.units_per_case.as_str(),
                        reason.as_str(),
                    ])
                    .map_err(|error| failed(&error))?;
            }
        }
    }
    let bytes = writer
        .into_inner()
        .map_err(|error| failed(&error.error().to_string()))?;
    String::from_utf8(bytes).map_err(|error| failed(&error))
}

fn number(value: Option<u64>) -> String {
    value.map(|value| value.to_string()).unwrap_or_default()
}

/// Writing equally wide records of `&str` into a `Vec` cannot fail.
fn failed(error: &dyn std::fmt::Display) -> EngineError {
    EngineError::new(
        ErrorCode::Internal,
        format!("the export could not be written: {error}"),
    )
}

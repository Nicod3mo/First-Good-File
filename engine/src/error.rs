//! The error envelope shared by every exported function.

use std::fmt;

use serde::Serialize;

/// Machine-readable category of a failed call, sent as `error.code`.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum ErrorCode {
    /// The CSV text cannot be read as a header row plus equally wide data rows.
    InvalidCsv,
    /// The recipe JSON is malformed or breaks a recipe rule.
    InvalidRecipe,
    /// A binding does not name exactly one header of the CSV.
    UnknownHeader,
    /// An input is over one of the engine [limits](crate::limits).
    TooLarge,
    /// The edits JSON is malformed or names a row the CSV does not have.
    InvalidEdits,
    /// `export_csv` was asked for something other than `accepted` or `rejected`.
    InvalidRequest,
    /// The engine failed in a way its inputs cannot cause. Never expected.
    Internal,
}

impl ErrorCode {
    /// The code as it appears in the JSON envelope.
    #[must_use]
    pub fn as_str(self) -> &'static str {
        match self {
            Self::InvalidCsv => "invalid_csv",
            Self::InvalidRecipe => "invalid_recipe",
            Self::UnknownHeader => "unknown_header",
            Self::TooLarge => "too_large",
            Self::InvalidEdits => "invalid_edits",
            Self::InvalidRequest => "invalid_request",
            Self::Internal => "internal",
        }
    }
}

/// A failed call: a code for programs and a sentence for the analyst.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct EngineError {
    /// What kind of input was rejected.
    pub code: ErrorCode,
    /// What is wrong, naming the row, column, step or field involved.
    pub message: String,
}

impl EngineError {
    pub(crate) fn new(code: ErrorCode, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
        }
    }
}

impl fmt::Display for EngineError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: {}", self.code.as_str(), self.message)
    }
}

impl std::error::Error for EngineError {}

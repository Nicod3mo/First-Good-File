//! CSV text to a table of text cells, within the engine limits.

use csv::{ReaderBuilder, StringRecord};

use crate::error::{EngineError, ErrorCode};
use crate::limits::{MAX_CELL_CHARS, MAX_COLUMNS, MAX_CSV_BYTES, MAX_DATA_ROWS};

/// A parsed CSV file: the header row (spreadsheet row 1) and the data rows
/// (spreadsheet rows 2 and up), every row exactly as wide as the header.
#[derive(Debug, Clone)]
pub(crate) struct Table {
    headers: Vec<String>,
    rows: Vec<StringRecord>,
}

impl Table {
    /// Reads `text` as comma-separated values with a header row.
    ///
    /// Quoted fields may hold commas, quotes and line breaks; a leading UTF-8
    /// byte order mark is ignored, as are completely empty lines. A data row
    /// is one CSV record, so its number is its position after the header + 1.
    pub(crate) fn parse(text: &str) -> Result<Self, EngineError> {
        if text.len() > MAX_CSV_BYTES {
            return Err(EngineError::new(
                ErrorCode::TooLarge,
                format!(
                    "the CSV is {} bytes; the limit is {MAX_CSV_BYTES} bytes (5 MiB)",
                    text.len()
                ),
            ));
        }
        let text = text.strip_prefix('\u{feff}').unwrap_or(text);
        let mut records = ReaderBuilder::new()
            .has_headers(false)
            .flexible(true)
            .from_reader(text.as_bytes())
            .into_records();

        let header = match records.next() {
            Some(record) => record.map_err(|error| unreadable(&error))?,
            None => {
                return Err(EngineError::new(
                    ErrorCode::InvalidCsv,
                    "the CSV is empty; its first row must hold the column headers",
                ));
            }
        };
        let width = header.len();
        if width > MAX_COLUMNS {
            return Err(EngineError::new(
                ErrorCode::TooLarge,
                format!("the CSV has {width} columns; the limit is {MAX_COLUMNS}"),
            ));
        }
        check_cells(&header, 1)?;

        let mut rows = Vec::new();
        for (index, record) in records.enumerate() {
            if index >= MAX_DATA_ROWS {
                return Err(EngineError::new(
                    ErrorCode::TooLarge,
                    format!("the CSV has more than {MAX_DATA_ROWS} data rows"),
                ));
            }
            let record = record.map_err(|error| unreadable(&error))?;
            let row = index.saturating_add(2);
            if record.len() != width {
                return Err(EngineError::new(
                    ErrorCode::InvalidCsv,
                    format!(
                        "row {row} has {} but the header row has {}; every row needs one cell per column",
                        cells(record.len()),
                        cells(width)
                    ),
                ));
            }
            check_cells(&record, row)?;
            rows.push(record);
        }

        Ok(Self {
            headers: header.iter().map(str::to_owned).collect(),
            rows,
        })
    }

    /// The header row, in column order.
    pub(crate) fn headers(&self) -> &[String] {
        &self.headers
    }

    /// The data rows; the row at index `i` is spreadsheet row `i + 2`.
    pub(crate) fn rows(&self) -> &[StringRecord] {
        &self.rows
    }

    /// How many data rows there are.
    pub(crate) fn row_count(&self) -> usize {
        self.rows.len()
    }
}

fn check_cells(record: &StringRecord, row: usize) -> Result<(), EngineError> {
    for (index, cell) in record.iter().enumerate() {
        // A cell of at most MAX_CELL_CHARS bytes cannot hold more characters.
        if cell.len() <= MAX_CELL_CHARS {
            continue;
        }
        let chars = cell.chars().count();
        if chars > MAX_CELL_CHARS {
            return Err(EngineError::new(
                ErrorCode::TooLarge,
                format!(
                    "row {row}, column {} has {chars} characters; the limit is {MAX_CELL_CHARS} per cell",
                    index.saturating_add(1)
                ),
            ));
        }
    }
    Ok(())
}

fn cells(count: usize) -> String {
    if count == 1 {
        "1 cell".to_owned()
    } else {
        format!("{count} cells")
    }
}

/// The reader works on a `&str`, so I/O and UTF-8 errors cannot occur and a
/// flexible reader never reports unequal lengths; kept as a typed error anyway.
fn unreadable(error: &csv::Error) -> EngineError {
    EngineError::new(
        ErrorCode::InvalidCsv,
        format!("the CSV could not be read: {error}"),
    )
}

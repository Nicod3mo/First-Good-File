//! CSV text to a table of text cells, within the engine limits.

use csv::{ReaderBuilder, StringRecord};

use crate::error::{EngineError, ErrorCode};
use crate::limits::{MAX_CELL_CHARS, MAX_COLUMNS, MAX_CSV_BYTES, MAX_DATA_ROWS};

/// A parsed CSV file: the header row and the data rows, each numbered as a
/// spreadsheet shows it. A data row may hold more or fewer cells than the
/// header; judging rejects it then (see `process`).
#[derive(Debug, Clone)]
pub(crate) struct Table {
    headers: Vec<String>,
    rows: Vec<DataRow>,
    blank_rows: usize,
    delimiter: u8,
}

/// One data row and its spreadsheet row number.
#[derive(Debug, Clone)]
pub(crate) struct DataRow {
    /// Spreadsheet row number: with the header on row 1, data starts on row 2.
    pub(crate) number: usize,
    pub(crate) cells: StringRecord,
}

impl Table {
    /// Reads `text` as separated values with a header row.
    ///
    /// The separator is a comma unless the header row holds more semicolons
    /// or tabs (see `detect_delimiter`). Quoted fields may hold separators,
    /// quotes and line breaks, and a leading UTF-8 byte order mark is ignored.
    /// Rows keep the numbers a spreadsheet shows: empty lines count as rows
    /// and a line break inside a quoted cell does not. Rows whose cells are
    /// all blank are skipped and counted.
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
        let delimiter = detect_delimiter(text);
        // Checked before any row: the open cell swallows the rest of the
        // file, which would otherwise surface as an oversized cell instead.
        if let Some(row) = unclosed_quote_row(text, delimiter) {
            return Err(EngineError::new(
                ErrorCode::InvalidCsv,
                format!(
                    "row {row} opens a quoted cell that is never closed, so the rest of the file ran into it; check that row for a stray double quote"
                ),
            ));
        }
        let mut numbers = RowNumbers::new(text);
        let mut records = ReaderBuilder::new()
            .has_headers(false)
            .flexible(true)
            .delimiter(delimiter)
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
        let header_row = numbers.next(&header);
        let width = header.len();
        if width > MAX_COLUMNS {
            return Err(EngineError::new(
                ErrorCode::TooLarge,
                format!("the CSV has {width} columns; the limit is {MAX_COLUMNS}"),
            ));
        }
        check_cells(&header, header_row)?;

        let mut rows: Vec<DataRow> = Vec::new();
        let mut blank_rows = 0_usize;
        for record in records {
            let record = record.map_err(|error| unreadable(&error))?;
            let row = numbers.next(&record);
            if record.iter().all(|cell| cell.trim().is_empty()) {
                blank_rows = blank_rows.saturating_add(1);
                continue;
            }
            if rows.len() >= MAX_DATA_ROWS {
                return Err(EngineError::new(
                    ErrorCode::TooLarge,
                    format!("the CSV has more than {MAX_DATA_ROWS} data rows"),
                ));
            }
            check_cells(&record, row)?;
            rows.push(DataRow {
                number: row,
                cells: record,
            });
        }

        Ok(Self {
            headers: header.iter().map(str::to_owned).collect(),
            rows,
            blank_rows,
            delimiter,
        })
    }

    /// The header row, in column order.
    pub(crate) fn headers(&self) -> &[String] {
        &self.headers
    }

    /// How many columns the header row has.
    pub(crate) fn width(&self) -> usize {
        self.headers.len()
    }

    /// The cell separator that was detected: `,`, `;` or a tab.
    pub(crate) fn delimiter(&self) -> char {
        char::from(self.delimiter)
    }

    /// The data rows in file order (ascending row numbers), blank rows left out.
    pub(crate) fn rows(&self) -> &[DataRow] {
        &self.rows
    }

    /// How many data rows there are, blank rows left out.
    pub(crate) fn row_count(&self) -> usize {
        self.rows.len()
    }

    /// How many rows were skipped because every cell was blank.
    pub(crate) fn blank_rows(&self) -> usize {
        self.blank_rows
    }

    /// Whether `number` is the row number of a data row.
    pub(crate) fn has_row(&self, number: usize) -> bool {
        self.rows
            .binary_search_by_key(&number, |row| row.number)
            .is_ok()
    }

    /// The first and last data row numbers, if there are data rows.
    pub(crate) fn row_span(&self) -> Option<(usize, usize)> {
        Some((self.rows.first()?.number, self.rows.last()?.number))
    }
}

/// Spreadsheet row numbers for the records of one CSV text, in reading order.
///
/// The CSV reader skips empty lines, but a spreadsheet shows them as rows, so
/// they are counted back in; a line break inside a quoted cell stays in its
/// row. `\r\n`, a lone `\r` and a lone `\n` each end one line.
struct RowNumbers<'a> {
    text: &'a [u8],
    /// Bytes before `cursor` have been scanned for line breaks.
    cursor: usize,
    /// Line breaks before `cursor`.
    breaks: usize,
    /// Line breaks inside the cells of the records numbered so far.
    inside: usize,
    /// The last row number handed out.
    last: usize,
}

impl<'a> RowNumbers<'a> {
    fn new(text: &'a str) -> Self {
        Self {
            text: text.as_bytes(),
            cursor: 0,
            breaks: 0,
            inside: 0,
            last: 0,
        }
    }

    /// The row number of `record`, the next record the reader returned.
    fn next(&mut self, record: &StringRecord) -> usize {
        // The reader reports where it began reading the record: before the
        // rest of a `\r\n` and any empty lines it skipped. The record itself
        // starts after them (a record never starts with a line break).
        let mut start = record
            .position()
            .and_then(|position| usize::try_from(position.byte()).ok())
            .unwrap_or(self.cursor)
            .max(self.cursor);
        while matches!(self.text.get(start), Some(b'\r' | b'\n')) {
            start = start.saturating_add(1);
        }
        self.scan_to(start);

        let line = self.breaks.saturating_add(1);
        let row = line
            .saturating_sub(self.inside)
            .max(self.last.saturating_add(1));
        let inside = record
            .iter()
            .map(|cell| line_breaks(cell.as_bytes(), None))
            .fold(0_usize, usize::saturating_add);
        self.inside = self.inside.saturating_add(inside);
        self.last = row;
        row
    }

    fn scan_to(&mut self, end: usize) {
        let end = end.min(self.text.len());
        if let Some(chunk) = self.text.get(self.cursor..end) {
            let before = self
                .cursor
                .checked_sub(1)
                .and_then(|index| self.text.get(index))
                .copied();
            self.breaks = self.breaks.saturating_add(line_breaks(chunk, before));
        }
        self.cursor = self.cursor.max(end);
    }
}

/// The cell separator, read from the header row (the first line that is not
/// empty): a comma unless that row holds more semicolons or tabs than commas.
/// Spreadsheets in many locales save "CSV" with semicolons, and text exports
/// use tabs. Separators inside quoted cells do not count; quotes follow the
/// reader's rules (see `unclosed_quote_row`), with any of the three
/// separators starting a new cell, so `TV 55" screen` holds no quoted cell.
fn detect_delimiter(text: &str) -> u8 {
    let (mut commas, mut semicolons, mut tabs) = (0_usize, 0_usize, 0_usize);
    let mut quoted = false;
    let mut at_cell_start = true;
    let mut bytes = text
        .bytes()
        .skip_while(|byte| matches!(byte, b'\r' | b'\n'))
        .peekable();
    while let Some(byte) = bytes.next() {
        if quoted {
            if byte == b'"' {
                if bytes.peek() == Some(&b'"') {
                    bytes.next();
                } else {
                    quoted = false;
                }
            }
            continue;
        }
        match byte {
            b'"' if at_cell_start => quoted = true,
            b'\r' | b'\n' => break,
            b',' => commas = commas.saturating_add(1),
            b';' => semicolons = semicolons.saturating_add(1),
            b'\t' => tabs = tabs.saturating_add(1),
            _ => {}
        }
        at_cell_start = matches!(byte, b',' | b';' | b'\t');
    }
    if semicolons > commas && semicolons >= tabs {
        b';'
    } else if tabs > commas && tabs > semicolons {
        b'\t'
    } else {
        b','
    }
}

/// The spreadsheet row of a quoted cell that opens with `"` and is never
/// closed, if there is one: it swallows the rest of the file. As for the
/// reader, a quote opens a quoted cell only as the cell's first character,
/// `""` inside one is a literal quote, and a quote anywhere else is an
/// ordinary character. Rows are counted as in `RowNumbers`: each line break
/// outside quotes ends one (`\r\n` once), empty lines included.
fn unclosed_quote_row(text: &str, delimiter: u8) -> Option<usize> {
    let mut row = 1_usize;
    let mut opened_on = row;
    let mut quoted = false;
    let mut at_cell_start = true;
    let mut previous = None;
    let mut bytes = text.bytes().peekable();
    while let Some(byte) = bytes.next() {
        if quoted {
            if byte == b'"' {
                if bytes.peek() == Some(&b'"') {
                    bytes.next();
                } else {
                    quoted = false;
                }
            }
        } else if byte == b'"' && at_cell_start {
            quoted = true;
            opened_on = row;
            at_cell_start = false;
        } else {
            if byte == b'\r' || (byte == b'\n' && previous != Some(b'\r')) {
                row = row.saturating_add(1);
            }
            at_cell_start = byte == delimiter || byte == b'\r' || byte == b'\n';
        }
        previous = Some(byte);
    }
    quoted.then_some(opened_on)
}

/// Counts line breaks in `bytes`; `before` is the byte just before them, so a
/// `\r\n` split across two chunks counts once.
fn line_breaks(bytes: &[u8], before: Option<u8>) -> usize {
    let mut previous = before;
    let mut count = 0_usize;
    for &byte in bytes {
        if byte == b'\r' || (byte == b'\n' && previous != Some(b'\r')) {
            count = count.saturating_add(1);
        }
        previous = Some(byte);
    }
    count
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

/// "1 cell", "3 cells".
pub(crate) fn cells(count: usize) -> String {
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

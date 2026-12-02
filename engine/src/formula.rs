//! Text that a spreadsheet would run as a formula.
//!
//! Spreadsheets treat a cell that starts with `=`, `+`, `-` or `@` as a
//! formula, which can fetch URLs or run commands when a CSV is opened. The
//! engine rejects such SKUs (so the accepted feed stays exact and safe) and
//! defuses such cells in `rejected.csv`, which echoes the supplier's text.

/// The first character of `text` (ignoring surrounding whitespace) when a
/// spreadsheet would run it as a formula. Plain numbers such as `-1` or
/// `+2.5` are numbers, not formulas.
pub(crate) fn formula_start(text: &str) -> Option<char> {
    let trimmed = text.trim();
    let first = trimmed.chars().next()?;
    (matches!(first, '=' | '+' | '-' | '@') && !is_plain_number(trimmed)).then_some(first)
}

/// An optional sign, then digits with at most one decimal point (`-1`, `+2.5`, `-.5`).
fn is_plain_number(text: &str) -> bool {
    let unsigned = text.strip_prefix(['+', '-']).unwrap_or(text);
    let (whole, fraction) = unsigned.split_once('.').unwrap_or((unsigned, ""));
    !(whole.is_empty() && fraction.is_empty())
        && whole.bytes().all(|byte| byte.is_ascii_digit())
        && fraction.bytes().all(|byte| byte.is_ascii_digit())
}

//! Hard limits that keep every call bounded in time and memory.
//!
//! Inputs over a limit are refused with the `too_large` error code (sizes and
//! counts of the CSV, edits and recipe) or `invalid_recipe` (recipe rules).
//! Character limits count Unicode scalar values, not bytes.

/// Largest CSV text, in bytes (5 MiB).
pub const MAX_CSV_BYTES: usize = 5_242_880;

/// Most data rows (rows after the header row) in one CSV.
pub const MAX_DATA_ROWS: usize = 50_000;

/// Most columns in one CSV.
pub const MAX_COLUMNS: usize = 256;

/// Longest cell, in characters. Also applies to edited cell text.
pub const MAX_CELL_CHARS: usize = 1_000;

/// Largest recipe JSON, in bytes (64 KiB, the server's request body limit).
pub const MAX_RECIPE_BYTES: usize = 65_536;

/// Largest edits JSON, in bytes (5 MiB, the same as the CSV).
pub const MAX_EDITS_BYTES: usize = 5_242_880;

/// Most steps in one recipe.
pub const MAX_STEPS: usize = 16;

/// Most instruction lines in one recipe.
pub const MAX_INSTRUCTIONS: usize = 16;

/// Longest instruction line, in characters.
pub const MAX_INSTRUCTION_CHARS: usize = 200;

/// Longest header name a binding may hold, in characters.
pub const MAX_BINDING_CHARS: usize = 128;

/// Longest `strip_prefix` prefix, in characters.
pub const MAX_PREFIX_CHARS: usize = 32;

/// Largest whole number for cases, units per case, units and total units:
/// 2^53 - 1, the largest integer a browser (JavaScript number) holds exactly,
/// so the review shows the same digits as the export. Larger values are
/// rejected with a reason ("cases is too large", "units overflow", ...).
pub const MAX_WHOLE_NUMBER: u64 = 9_007_199_254_740_991;

/// Most row numbers one duplicate-SKU reason lists before ending with
/// "and N more". Keeps the result linear in the number of rows even when
/// thousands of rows share one SKU.
pub const MAX_LISTED_DUPLICATE_ROWS: usize = 20;

//! First Good File data engine.
//!
//! Turns a supplier stock spreadsheet (CSV text) and a versioned recipe into
//! an accepted inventory feed plus an explained rejection for every other
//! row. Each judged row keeps its spreadsheet row number (the header row is
//! row 1), its original cell text, its normalized values and its reasons.
//!
//! In the browser the CSV is handed over by the page and never leaves it. The
//! boundary is three functions that take and return JSON text:
//!
//! * [`inspect`] lists the headers, counts the data rows and suggests bindings.
//! * [`process`] judges every row with a recipe and optional cell edits.
//! * [`export_csv`] renders the accepted or the rejected rows as CSV text.
//!
//! They never panic: every failure is returned as
//! `{"ok":false,"error":{"code":"…","message":"…"}}` with an [`ErrorCode`].
//! Inputs are bounded by [`limits`], arithmetic on cell values is checked,
//! and the crate denies the constructs that could panic.

#![deny(unsafe_code)]
#![deny(
    clippy::arithmetic_side_effects,
    clippy::expect_used,
    clippy::indexing_slicing,
    clippy::panic,
    clippy::string_slice,
    clippy::todo,
    clippy::unimplemented,
    clippy::unreachable,
    clippy::unwrap_used
)]

mod api;
mod edits;
mod error;
mod export;
mod formula;
mod inspect;
pub mod limits;
mod process;
mod recipe;
mod table;
mod wasm;

pub use error::{EngineError, ErrorCode};
pub use recipe::{Bindings, Placement, RECIPE_VERSION, Recipe, Step};
pub use wasm::{export_csv, inspect, process};

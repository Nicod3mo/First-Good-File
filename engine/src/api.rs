//! JSON in, JSON out: parse the inputs, run the engine, encode the envelope.

use serde::Serialize;

use crate::edits::Edits;
use crate::error::EngineError;
use crate::export::{self, ExportKind};
use crate::inspect::{self, Suggested};
use crate::process::{self, JudgedRow, Judgement, RowOrder};
use crate::recipe::{Bindings, Recipe};
use crate::table::Table;

/// Sent only if encoding a response fails, which its types rule out.
const ENCODE_FAILURE: &str = r#"{"ok":false,"error":{"code":"internal","message":"the engine could not encode its response"}}"#;

#[derive(Serialize)]
struct InspectResponse<'a> {
    ok: bool,
    headers: &'a [String],
    rows: usize,
    blank_rows: usize,
    delimiter: char,
    suggested: Suggested,
}

#[derive(Serialize)]
struct ProcessResponse<'a> {
    ok: bool,
    headers: &'a [String],
    bindings: &'a Bindings,
    rows: &'a [JudgedRow],
    accepted: usize,
    rejected: usize,
    total_units: Option<u64>,
    total_units_overflow: bool,
    order: RowOrder,
    edited: &'a [usize],
    blank_rows: usize,
}

#[derive(Serialize)]
struct ExportResponse<'a> {
    ok: bool,
    filename: &'a str,
    csv: &'a str,
}

#[derive(Serialize)]
struct ErrorResponse<'a> {
    ok: bool,
    error: &'a EngineError,
}

pub(crate) fn inspect(csv: &str) -> String {
    respond(inspect_json(csv))
}

pub(crate) fn process(csv: &str, recipe: &str, edits: &str) -> String {
    respond(process_json(csv, recipe, edits))
}

pub(crate) fn export_csv(csv: &str, recipe: &str, edits: &str, which: &str) -> String {
    respond(export_json(csv, recipe, edits, which))
}

fn inspect_json(csv: &str) -> Result<String, EngineError> {
    let table = Table::parse(csv)?;
    Ok(encode(&InspectResponse {
        ok: true,
        headers: table.headers(),
        rows: table.row_count(),
        blank_rows: table.blank_rows(),
        delimiter: table.delimiter(),
        suggested: inspect::suggest(table.headers()),
    }))
}

fn process_json(csv: &str, recipe: &str, edits: &str) -> Result<String, EngineError> {
    let run = Run::new(csv, recipe, edits)?;
    let judgement = &run.judgement;
    Ok(encode(&ProcessResponse {
        ok: true,
        headers: run.table.headers(),
        bindings: run.recipe.bindings(),
        rows: &judgement.rows,
        accepted: judgement.accepted,
        rejected: judgement.rejected,
        total_units: judgement.total_units,
        total_units_overflow: judgement.total_units_overflow,
        order: judgement.order,
        edited: &judgement.edited,
        blank_rows: run.table.blank_rows(),
    }))
}

fn export_json(csv: &str, recipe: &str, edits: &str, which: &str) -> Result<String, EngineError> {
    let kind = ExportKind::parse(which)?;
    let run = Run::new(csv, recipe, edits)?;
    let text = export::render(kind, &run.judgement.rows)?;
    Ok(encode(&ExportResponse {
        ok: true,
        filename: kind.filename(),
        csv: &text,
    }))
}

/// One engine run. Inputs are checked in a fixed order, so the first problem
/// reported is stable: CSV, recipe, bindings against the headers, edits.
struct Run {
    table: Table,
    recipe: Recipe,
    judgement: Judgement,
}

impl Run {
    fn new(csv: &str, recipe: &str, edits: &str) -> Result<Self, EngineError> {
        let table = Table::parse(csv)?;
        let recipe = Recipe::from_json(recipe)?;
        let columns = recipe.bindings().resolve(table.headers())?;
        let edits = Edits::parse(edits, &table)?;
        let judgement = process::judge(&table, columns, recipe.steps(), &edits);
        Ok(Self {
            table,
            recipe,
            judgement,
        })
    }
}

fn respond(result: Result<String, EngineError>) -> String {
    result.unwrap_or_else(|error| {
        encode(&ErrorResponse {
            ok: false,
            error: &error,
        })
    })
}

fn encode<T: Serialize>(response: &T) -> String {
    serde_json::to_string(response).unwrap_or_else(|_| ENCODE_FAILURE.to_owned())
}

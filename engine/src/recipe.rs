//! The versioned recipe: header bindings, the human instructions and the steps.
//!
//! The Go server owns the instruction grammar and validates every recipe
//! before the page applies it. The engine re-checks each structural rule here
//! so a hand-edited or stale recipe can never reach the row logic. The
//! instruction lines are checked for count and length only: the steps are
//! what the engine runs, and keeping the lines consistent with them is the
//! grammar's job.

use serde::{Deserialize, Serialize};
use serde_json::Value;

use crate::error::{EngineError, ErrorCode};
use crate::limits::{
    MAX_BINDING_CHARS, MAX_INSTRUCTION_CHARS, MAX_INSTRUCTIONS, MAX_PREFIX_CHARS, MAX_RECIPE_BYTES,
    MAX_STEPS,
};

/// The only recipe version this engine reads and writes.
pub const RECIPE_VERSION: &str = "first-good-file.recipe.v1";

/// The header names that feed the three fields the engine judges.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Bindings {
    /// Header of the SKU column.
    pub sku: String,
    /// Header of the case-count column.
    pub cases: String,
    /// Header of the units-per-case (pack size) column.
    pub units_per_case: String,
}

impl Bindings {
    fn fields(&self) -> [(&'static str, &str); 3] {
        [
            ("sku", self.sku.as_str()),
            ("cases", self.cases.as_str()),
            ("units_per_case", self.units_per_case.as_str()),
        ]
    }

    /// Finds the column of each bound header. Every binding must name exactly
    /// one header of the CSV.
    pub(crate) fn resolve(&self, headers: &[String]) -> Result<Columns, EngineError> {
        Ok(Columns {
            sku: column(headers, "sku", &self.sku)?,
            cases: column(headers, "cases", &self.cases)?,
            units_per_case: column(headers, "units_per_case", &self.units_per_case)?,
        })
    }
}

/// Zero-based column positions of the three bound headers.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) struct Columns {
    pub(crate) sku: usize,
    pub(crate) cases: usize,
    pub(crate) units_per_case: usize,
}

/// Where the `order` step puts rejected rows.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Placement {
    /// Rejected rows before accepted rows.
    First,
    /// Rejected rows after accepted rows.
    Last,
}

/// One validated recipe step.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Step {
    /// `strip_prefix`: remove `prefix` from the start of the SKU when it is there.
    StripPrefix {
        /// The exact, case-sensitive text to remove.
        prefix: String,
    },
    /// `multiply`: units = cases × units per case, with overflow checked.
    Multiply,
    /// `reject_duplicates`: reject every row whose normalized SKU is shared.
    RejectDuplicates,
    /// `order`: list rejected rows first or last.
    Order {
        /// Where the rejected rows go.
        rejected: Placement,
    },
}

/// A recipe that passed every rule of `first-good-file.recipe.v1`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Recipe {
    bindings: Bindings,
    instructions: Vec<String>,
    steps: Vec<Step>,
}

impl Recipe {
    /// Parses and validates a `first-good-file.recipe.v1` JSON document.
    ///
    /// # Errors
    ///
    /// `too_large` over [`MAX_RECIPE_BYTES`], otherwise `invalid_recipe`
    /// naming the field, step or rule that failed.
    pub fn from_json(text: &str) -> Result<Self, EngineError> {
        if text.len() > MAX_RECIPE_BYTES {
            return Err(EngineError::new(
                ErrorCode::TooLarge,
                format!(
                    "the recipe is {} bytes; the limit is {MAX_RECIPE_BYTES} bytes",
                    text.len()
                ),
            ));
        }
        let document: Value = serde_json::from_str(text)
            .map_err(|error| invalid(format!("the recipe is not valid JSON: {error}")))?;
        let Some(object) = document.as_object() else {
            return Err(invalid("the recipe must be a JSON object"));
        };
        match object.get("version") {
            Some(Value::String(version)) if version == RECIPE_VERSION => {}
            Some(Value::String(version)) => {
                return Err(invalid(format!(
                    "recipe version must be {RECIPE_VERSION:?}, not {version:?}"
                )));
            }
            Some(_) => return Err(invalid("recipe version must be a string")),
            None => {
                return Err(invalid(format!(
                    "the recipe has no version; expected {RECIPE_VERSION:?}"
                )));
            }
        }

        let file: RecipeIn = serde_json::from_value(document)
            .map_err(|error| invalid(format!("the recipe is not valid: {error}")))?;
        check_bindings(&file.bindings)?;
        check_instructions(&file.instructions)?;
        let steps = parse_steps(file.steps)?;
        Ok(Self {
            bindings: file.bindings,
            instructions: file.instructions,
            steps,
        })
    }

    /// Serializes the recipe as a pretty-printed `first-good-file.recipe.v1`
    /// document that [`Recipe::from_json`] reads back to an equal recipe.
    #[must_use]
    pub fn to_json(&self) -> String {
        let file = RecipeOut {
            version: RECIPE_VERSION,
            bindings: &self.bindings,
            instructions: &self.instructions,
            steps: self.steps.iter().map(StepFile::from_step).collect(),
        };
        // Strings, vectors and structs always serialize; the default is unreachable.
        serde_json::to_string_pretty(&file).unwrap_or_default()
    }

    /// The header bindings.
    #[must_use]
    pub fn bindings(&self) -> &Bindings {
        &self.bindings
    }

    /// The human form of the steps, one instruction per line.
    #[must_use]
    pub fn instructions(&self) -> &[String] {
        &self.instructions
    }

    /// The validated steps, in recipe order.
    #[must_use]
    pub fn steps(&self) -> &[Step] {
        &self.steps
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct RecipeIn {
    #[allow(dead_code)] // checked before the typed parse
    version: String,
    bindings: Bindings,
    #[serde(default)]
    instructions: Vec<String>,
    steps: Vec<Value>,
}

#[derive(Serialize)]
struct RecipeOut<'a> {
    version: &'static str,
    bindings: &'a Bindings,
    instructions: &'a [String],
    steps: Vec<StepFile>,
}

/// The JSON shape of a step: an `op` plus the fields that op allows.
#[derive(Default, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct StepFile {
    op: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    field: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    prefix: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    left: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    right: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    into: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    rejected: Option<String>,
}

impl StepFile {
    fn from_step(step: &Step) -> Self {
        let text = |value: &str| Some(value.to_owned());
        match step {
            Step::StripPrefix { prefix } => Self {
                op: "strip_prefix".to_owned(),
                field: text("sku"),
                prefix: Some(prefix.clone()),
                ..Self::default()
            },
            Step::Multiply => Self {
                op: "multiply".to_owned(),
                left: text("cases"),
                right: text("units_per_case"),
                into: text("units"),
                ..Self::default()
            },
            Step::RejectDuplicates => Self {
                op: "reject_duplicates".to_owned(),
                field: text("sku"),
                ..Self::default()
            },
            Step::Order { rejected } => Self {
                op: "order".to_owned(),
                rejected: text(match rejected {
                    Placement::First => "first",
                    Placement::Last => "last",
                }),
                ..Self::default()
            },
        }
    }

    fn into_step(self, number: usize) -> Result<Step, EngineError> {
        match self.op.as_str() {
            "strip_prefix" => {
                self.allow_only(number, &["field", "prefix"])?;
                self.expect(number, "field", self.field.as_deref(), "sku")?;
                let prefix = self.prefix.unwrap_or_default();
                check_prefix(number, &prefix)?;
                Ok(Step::StripPrefix { prefix })
            }
            "multiply" => {
                self.allow_only(number, &["left", "right", "into"])?;
                self.expect(number, "left", self.left.as_deref(), "cases")?;
                self.expect(number, "right", self.right.as_deref(), "units_per_case")?;
                self.expect(number, "into", self.into.as_deref(), "units")?;
                Ok(Step::Multiply)
            }
            "reject_duplicates" => {
                self.allow_only(number, &["field"])?;
                self.expect(number, "field", self.field.as_deref(), "sku")?;
                Ok(Step::RejectDuplicates)
            }
            "order" => {
                self.allow_only(number, &["rejected"])?;
                let rejected = match self.rejected.as_deref() {
                    Some("first") => Placement::First,
                    Some("last") => Placement::Last,
                    _ => {
                        return Err(invalid(format!(
                            "step {number} (order): rejected must be \"first\" or \"last\""
                        )));
                    }
                };
                Ok(Step::Order { rejected })
            }
            other => Err(invalid(format!(
                "step {number}: unknown op {other:?}; the supported ops are strip_prefix, multiply, reject_duplicates and order"
            ))),
        }
    }

    fn allow_only(&self, number: usize, allowed: &[&str]) -> Result<(), EngineError> {
        let present = [
            ("field", self.field.is_some()),
            ("prefix", self.prefix.is_some()),
            ("left", self.left.is_some()),
            ("right", self.right.is_some()),
            ("into", self.into.is_some()),
            ("rejected", self.rejected.is_some()),
        ];
        for (name, is_present) in present {
            if is_present && !allowed.contains(&name) {
                return Err(invalid(format!(
                    "step {number} ({}): unexpected field {name:?}",
                    self.op
                )));
            }
        }
        Ok(())
    }

    fn expect(
        &self,
        number: usize,
        name: &str,
        actual: Option<&str>,
        wanted: &str,
    ) -> Result<(), EngineError> {
        if actual == Some(wanted) {
            Ok(())
        } else {
            Err(invalid(format!(
                "step {number} ({}): {name} must be {wanted:?}",
                self.op
            )))
        }
    }
}

fn parse_steps(values: Vec<Value>) -> Result<Vec<Step>, EngineError> {
    let count = values.len();
    if count == 0 || count > MAX_STEPS {
        return Err(invalid(format!(
            "a recipe needs 1 to {MAX_STEPS} steps; this one has {count}"
        )));
    }
    let mut steps: Vec<Step> = Vec::with_capacity(count);
    for (index, value) in values.into_iter().enumerate() {
        let number = index.saturating_add(1);
        if !value.is_object() {
            return Err(invalid(format!("step {number} must be a JSON object")));
        }
        let file: StepFile = serde_json::from_value(value)
            .map_err(|error| invalid(format!("step {number}: {error}")))?;
        let step = file.into_step(number)?;
        let single = match step {
            Step::StripPrefix { .. } => None,
            Step::Multiply => Some("multiply"),
            Step::RejectDuplicates => Some("reject_duplicates"),
            Step::Order { .. } => Some("order"),
        };
        if let Some(op) = single
            && steps
                .iter()
                .any(|seen| std::mem::discriminant(seen) == std::mem::discriminant(&step))
        {
            return Err(invalid(format!(
                "step {number} ({op}): a recipe can have only one {op} step"
            )));
        }
        steps.push(step);
    }
    if let Some(position) = steps
        .iter()
        .position(|step| matches!(step, Step::Order { .. }))
        && position.saturating_add(1) != steps.len()
    {
        return Err(invalid(format!(
            "step {} (order): order must be the last step",
            position.saturating_add(1)
        )));
    }
    Ok(steps)
}

fn check_bindings(bindings: &Bindings) -> Result<(), EngineError> {
    for (field, header) in bindings.fields() {
        if header.trim().is_empty() {
            return Err(invalid(format!(
                "binding {field} is empty; bind it to one of the CSV headers"
            )));
        }
        if header.chars().count() > MAX_BINDING_CHARS {
            return Err(invalid(format!(
                "binding {field} is longer than {MAX_BINDING_CHARS} characters"
            )));
        }
    }
    let [(_, sku), (_, cases), (_, units_per_case)] = bindings.fields();
    let repeated = if sku == cases || sku == units_per_case {
        Some(sku)
    } else if cases == units_per_case {
        Some(cases)
    } else {
        None
    };
    match repeated {
        Some(header) => Err(invalid(format!(
            "bindings must name three different headers; {header:?} is bound more than once"
        ))),
        None => Ok(()),
    }
}

fn check_instructions(instructions: &[String]) -> Result<(), EngineError> {
    if instructions.len() > MAX_INSTRUCTIONS {
        return Err(invalid(format!(
            "a recipe can hold at most {MAX_INSTRUCTIONS} instructions; this one has {}",
            instructions.len()
        )));
    }
    for (index, line) in instructions.iter().enumerate() {
        if line.chars().count() > MAX_INSTRUCTION_CHARS {
            return Err(invalid(format!(
                "instruction {} is longer than {MAX_INSTRUCTION_CHARS} characters",
                index.saturating_add(1)
            )));
        }
    }
    Ok(())
}

/// A prefix is 1–32 printable characters: no control characters and no
/// whitespace other than the plain space.
fn check_prefix(number: usize, prefix: &str) -> Result<(), EngineError> {
    let length = prefix.chars().count();
    if length == 0 || length > MAX_PREFIX_CHARS {
        return Err(invalid(format!(
            "step {number} (strip_prefix): prefix must be 1 to {MAX_PREFIX_CHARS} characters"
        )));
    }
    if prefix
        .chars()
        .any(|c| c.is_control() || (c.is_whitespace() && c != ' '))
    {
        return Err(invalid(format!(
            "step {number} (strip_prefix): prefix must be printable (no tabs, line breaks or control characters)"
        )));
    }
    Ok(())
}

fn column(headers: &[String], field: &str, name: &str) -> Result<usize, EngineError> {
    let mut positions = headers
        .iter()
        .enumerate()
        .filter(|(_, header)| header.as_str() == name)
        .map(|(index, _)| index);
    match (positions.next(), positions.next()) {
        (Some(index), None) => Ok(index),
        (None, _) => Err(EngineError::new(
            ErrorCode::UnknownHeader,
            format!(
                "binding {field} names {name:?}, which is not a header in this CSV; the headers are {}",
                list_headers(headers)
            ),
        )),
        (Some(first), Some(second)) => Err(EngineError::new(
            ErrorCode::UnknownHeader,
            format!(
                "binding {field} names {name:?}, which heads more than one column (columns {} and {}); rename one of them so the binding is unambiguous",
                first.saturating_add(1),
                second.saturating_add(1)
            ),
        )),
    }
}

fn list_headers(headers: &[String]) -> String {
    const SHOWN: usize = 12;
    let mut list = headers
        .iter()
        .take(SHOWN)
        .map(|header| format!("{header:?}"))
        .collect::<Vec<_>>()
        .join(", ");
    let hidden = headers.len().saturating_sub(SHOWN);
    if hidden > 0 {
        list.push_str(&format!(" and {hidden} more"));
    }
    list
}

fn invalid(message: impl Into<String>) -> EngineError {
    EngineError::new(ErrorCode::InvalidRecipe, message)
}

//! Suggested bindings: a best guess at which headers hold the SKU, the case
//! count and the units per case. The analyst can bind any three headers.

use serde::Serialize;

use crate::limits::MAX_BINDING_CHARS;

/// One header name per field, or `None` (JSON `null`) when nothing fits.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize)]
pub(crate) struct Suggested {
    pub(crate) sku: Option<String>,
    pub(crate) cases: Option<String>,
    pub(crate) units_per_case: Option<String>,
}

/// Header names, lowercased with everything but letters and digits removed,
/// that mean the field, in order of preference.
const SKU_NAMES: &[&str] = &[
    "sku",
    "skucode",
    "skuid",
    "skuno",
    "skunumber",
    "itemcode",
    "itemno",
    "itemnumber",
    "itemid",
    "productcode",
    "productno",
    "productnumber",
    "productid",
    "partno",
    "partnumber",
    "articlecode",
    "articleno",
    "articlenumber",
    "code",
    "item",
];
const UNITS_PER_CASE_NAMES: &[&str] = &[
    "unitspercase",
    "unitpercase",
    "unitscase",
    "packsize",
    "pack",
    "casepack",
    "casesize",
    "innerpack",
    "packqty",
    "packquantity",
    "qtypercase",
    "quantitypercase",
    "unitspercarton",
    "unitsperpack",
    "percase",
];
const CASES_NAMES: &[&str] = &[
    "cases",
    "case",
    "casecount",
    "casescount",
    "numberofcases",
    "noofcases",
    "numcases",
    "caseqty",
    "casesqty",
    "casequantity",
    "qtycases",
    "quantitycases",
    "cartons",
    "cartoncount",
    "qty",
    "quantity",
];

/// Fallbacks: parts of a simplified header name, in order of preference.
const SKU_PARTS: &[&str] = &["sku", "itemcode", "productcode", "partnumber", "code"];
const UNITS_PER_CASE_PARTS: &[&str] = &["percase", "percarton", "packsize", "casesize", "pack"];
const CASES_PARTS: &[&str] = &["cases", "case", "carton", "qty", "quantity"];

/// Suggests a distinct header for each field. Units per case is chosen before
/// cases so "Units per case" is never taken as the case count. Blank headers,
/// headers that appear more than once and names too long to bind are skipped.
pub(crate) fn suggest(headers: &[String]) -> Suggested {
    let keys: Vec<Option<String>> = headers
        .iter()
        .map(|header| bindable(header, headers).then(|| simplify(header)))
        .collect();
    let mut taken = vec![false; headers.len()];
    let mut choose = |names: &[&str], parts: &[&str]| {
        let index = find(&keys, &taken, |key| {
            names.iter().position(|name| key == *name)
        })
        .or_else(|| {
            find(&keys, &taken, |key| {
                parts.iter().position(|part| key.contains(part))
            })
        })?;
        if let Some(slot) = taken.get_mut(index) {
            *slot = true;
        }
        headers.get(index).cloned()
    };
    let sku = choose(SKU_NAMES, SKU_PARTS);
    let units_per_case = choose(UNITS_PER_CASE_NAMES, UNITS_PER_CASE_PARTS);
    let cases = choose(CASES_NAMES, CASES_PARTS);
    Suggested {
        sku,
        cases,
        units_per_case,
    }
}

/// The untaken header with the best rank (lowest), ties going to the
/// leftmost column.
fn find(
    keys: &[Option<String>],
    taken: &[bool],
    rank: impl Fn(&str) -> Option<usize>,
) -> Option<usize> {
    keys.iter()
        .zip(taken)
        .enumerate()
        .filter(|(_, (_, taken))| !**taken)
        .filter_map(|(index, (key, _))| Some((rank(key.as_deref()?)?, index)))
        .min()
        .map(|(_, index)| index)
}

fn bindable(header: &str, headers: &[String]) -> bool {
    !header.trim().is_empty()
        && header.chars().count() <= MAX_BINDING_CHARS
        && headers
            .iter()
            .filter(|other| other.as_str() == header)
            .count()
            == 1
}

fn simplify(header: &str) -> String {
    header
        .chars()
        .filter(|c| c.is_alphanumeric())
        .flat_map(char::to_lowercase)
        .collect()
}

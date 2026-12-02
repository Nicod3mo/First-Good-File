import { FIELDS, FIELD_LABELS, type Bindings, type Field } from "../types";
import { Callout, Panel } from "./Panel";

interface BindingPanelProps {
  headers: string[];
  bindings: Bindings | null;
  disabled: boolean;
  error: string | null;
  onChange: (field: Field, header: string) => void;
}

const HINTS: Record<Field, string> = {
  sku: "Item identifier, normalized by strip steps",
  cases: "Whole number of cases, 0 or more",
  units_per_case: "Pack size, a whole number of 1 or more",
};

const label = (header: string) => (header === "" ? "(blank header)" : header);

export function BindingPanel({ headers, bindings, disabled, error, onChange }: BindingPanelProps) {
  // A recipe names columns by header, so a name that heads two columns cannot be bound.
  const repeated = new Set(headers.filter((header, index) => headers.indexOf(header) !== index));

  return (
    <Panel
      id="panel-bindings"
      step="2"
      title="Columns"
      description="Bind any three headers. The recipe stores the header names. Picking a column another field uses swaps the two."
    >
      <div className="bindings">
        {FIELDS.map((field) => (
          <div className="field" key={field}>
            <label htmlFor={`bind-${field}`}>{FIELD_LABELS[field]}</label>
            <select
              id={`bind-${field}`}
              value={bindings?.[field] ?? ""}
              disabled={disabled || headers.length === 0}
              aria-describedby={`bind-${field}-hint`}
              onChange={(event) => onChange(field, event.target.value)}
            >
              {headers.length === 0 ? <option value="">Load a file first</option> : null}
              {bindings && !headers.includes(bindings[field]) && headers.length > 0 ? (
                <option value={bindings[field]} disabled>
                  {bindings[field]} (not in this file)
                </option>
              ) : null}
              {headers.map((header, index) => (
                <option key={`${index}:${header}`} value={header} disabled={repeated.has(header)}>
                  {repeated.has(header) ? `${label(header)} (column ${index + 1}, name repeated)` : label(header)}
                </option>
              ))}
            </select>
            <span className="hint" id={`bind-${field}-hint`}>
              {HINTS[field]}
            </span>
          </div>
        ))}
      </div>
      {repeated.size > 0 ? (
        <p className="hint" id="binding-repeated">
          {[...repeated].map((header) => `“${label(header)}”`).join(", ")}{" "}
          {repeated.size === 1 ? "heads" : "head"} more than one column. Rename the columns in the file to bind{" "}
          {repeated.size === 1 ? "it" : "them"}.
        </p>
      ) : null}
      {error ? <Callout id="binding-error" title={error} /> : null}
    </Panel>
  );
}

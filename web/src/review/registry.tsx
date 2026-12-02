import {
  defineRegistry,
  useBoundProp,
  type ComponentContext,
} from "@json-render/react";
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { CloseIcon, PencilIcon, UndoIcon } from "../components/icons";
import {
  EditRowParams,
  RevertRowParams,
  ShowMoreParams,
  reviewCatalog,
  type ReviewCatalog,
} from "./catalog";
import { withMoreRows, withoutRowEdit, withRowEdit } from "./model";

/**
 * The registry: React implementations for every catalog component plus the
 * catalog's action handlers. Components receive validated, resolved props
 * and talk back only through `emit` and two-way bound props.
 */

type Ctx<K extends keyof ReviewCatalog["data"]["components"]> = ComponentContext<ReviewCatalog, K>;

const ORDER_LABEL = {
  rejected_first: "rejected rows first",
  rejected_last: "rejected rows last",
  file: "file order",
} as const;

const integer = new Intl.NumberFormat("en-US");

function formatCount(value: number): string {
  return integer.format(value);
}

function ReviewLayoutView({ props, children }: Ctx<"ReviewLayout">) {
  return (
    <div className="review" data-order={props.order}>
      <p className="review-meta">
        {props.filename ? <span className="mono">{props.filename}</span> : null}
        <span>
          {props.instructions} instruction{props.instructions === 1 ? "" : "s"}
        </span>
        <span>{ORDER_LABEL[props.order]}</span>
      </p>
      {children}
    </div>
  );
}

function SummaryView({ props }: Ctx<"Summary">) {
  const units = props.unitsOverflow
    ? "overflow"
    : props.totalUnits === null
      ? "—"
      : formatCount(props.totalUnits);
  const unitsHint = props.unitsOverflow
    ? "the total does not fit in 64 bits"
    : props.totalUnits === null
      ? "add “multiply cases by units per case”"
      : "cases × units per case, accepted rows";
  const spoken =
    `${props.accepted} accepted, ${props.rejected} rejected, ` +
    (props.unitsOverflow
      ? "total units overflow."
      : props.totalUnits === null
        ? "total units not computed."
        : `${props.totalUnits} total units.`);
  return (
    <section className="summary" aria-labelledby="summary-title">
      <h2 id="summary-title" className="sr-only">
        Summary
      </h2>
      <div className="stat stat-accepted">
        <span className="stat-label">Accepted</span>
        <span id="accepted-count" className="stat-value">
          {formatCount(props.accepted)}
        </span>
        <span className="stat-hint">rows ready for the feed</span>
      </div>
      <div className="stat stat-rejected">
        <span className="stat-label">Rejected</span>
        <span id="rejected-count" className="stat-value">
          {formatCount(props.rejected)}
        </span>
        <span className="stat-hint">rows with a stated reason</span>
      </div>
      <div className="stat stat-units">
        <span className="stat-label">Total units</span>
        <span id="total-units" className="stat-value">
          {units}
        </span>
        <span className="stat-hint">{unitsHint}</span>
      </div>
      <p className="summary-foot">
        {formatCount(props.rows)} data row{props.rows === 1 ? "" : "s"}
        {props.blankRows > 0
          ? ` · ${formatCount(props.blankRows)} blank row${props.blankRows === 1 ? "" : "s"} skipped`
          : ""}
        {props.edited > 0 ? ` · ${props.edited} edited` : ""}
      </p>
      <p className="sr-only" aria-live="polite" aria-atomic="true">
        {spoken}
      </p>
    </section>
  );
}

const EMPTY_COPY = {
  rejected: "No rejected rows. Every row passed the recipe.",
  accepted: "No accepted rows yet.",
  all: "The file has no data rows.",
} as const;

function RowSectionView({ props, children }: Ctx<"RowSection">) {
  const titleId = `section-${props.kind}-title`;
  return (
    <section className={`section section-${props.kind}`} data-section={props.kind} aria-labelledby={titleId}>
      <header className="section-header">
        <h2 id={titleId}>
          {props.title}
          <span className="section-count">{formatCount(props.total)}</span>
        </h2>
        <p>{props.description}</p>
      </header>
      {props.total === 0 ? (
        <p className="section-empty">{EMPTY_COPY[props.kind]}</p>
      ) : (
        <ol className="rows">{children}</ol>
      )}
      {props.shown < props.total ? (
        <p className="section-foot">
          Showing {formatCount(props.shown)} of {formatCount(props.total)}. Exports always include every row.
        </p>
      ) : null}
    </section>
  );
}

function shown(text: string): ReactNode {
  return text === "" ? <span className="blank">blank</span> : text;
}

interface ValueCellProps {
  field: string;
  label: string;
  original: ReactNode;
  normalized: ReactNode;
  invalid: boolean;
  file?: string | null;
}

function ValueCell({ field, label, original, normalized, invalid, file }: ValueCellProps) {
  return (
    <div className={`cell${invalid ? " is-invalid" : ""}`} data-field={field}>
      <span className="cell-label">{label}</span>
      <span className="cell-original" data-kind="original">
        <span className="sr-only">original </span>
        {original}
      </span>
      <span className="cell-normalized" data-kind="normalized">
        <span className="cell-arrow" aria-hidden="true">
          →
        </span>
        <span className="sr-only">normalized </span>
        {normalized}
      </span>
      {file !== undefined && file !== null ? (
        <span className="cell-file">file: {shown(file)}</span>
      ) : null}
    </div>
  );
}

function RowCardView({ props, children }: Ctx<"RowCard">) {
  const { row, disposition, original, normalized, reasons, edited, file } = props;
  const titleId = `row-${row}-title`;
  const editedFrom = (field: "sku" | "cases" | "units_per_case") =>
    file && file[field] !== original[field] ? file[field] : null;
  const invalid = (value: unknown) => value === null;
  return (
    <li
      className={`row-card is-${disposition}`}
      data-row={row}
      data-disposition={disposition}
      aria-labelledby={titleId}
      tabIndex={-1}
    >
      <div className="row-head">
        <h3 id={titleId} className="row-title">
          Row {row}
          <span className="sr-only">, {disposition}</span>
        </h3>
        <span className={`badge badge-${disposition}`} aria-hidden="true">
          {disposition === "accepted" ? "Accepted" : "Rejected"}
        </span>
        {edited ? (
          <span className="chip-edited" title="This row has edits; the file is unchanged.">
            Edited
          </span>
        ) : null}
      </div>
      <div className="cells">
        <ValueCell
          field="sku"
          label="SKU"
          original={shown(original.sku)}
          normalized={normalized.sku === null || normalized.sku === "" ? <span className="none">missing</span> : normalized.sku}
          invalid={normalized.sku === null || normalized.sku === ""}
          file={editedFrom("sku")}
        />
        <ValueCell
          field="cases"
          label="Cases"
          original={shown(original.cases)}
          normalized={normalized.cases === null ? <span className="none">invalid</span> : formatCount(normalized.cases)}
          invalid={invalid(normalized.cases)}
          file={editedFrom("cases")}
        />
        <ValueCell
          field="units_per_case"
          label="Units / case"
          original={shown(original.units_per_case)}
          normalized={
            normalized.units_per_case === null ? <span className="none">invalid</span> : formatCount(normalized.units_per_case)
          }
          invalid={invalid(normalized.units_per_case)}
          file={editedFrom("units_per_case")}
        />
        <ValueCell
          field="units"
          label="Units"
          original={
            <span className="formula">
              {original.cases || "?"} × {original.units_per_case || "?"}
            </span>
          }
          normalized={normalized.units === null ? <span className="none">—</span> : formatCount(normalized.units)}
          invalid={false}
        />
      </div>
      {reasons.length > 0 ? (
        <ul className="reasons" aria-label={`Reasons row ${row} was rejected`}>
          {reasons.map((reason, index) => (
            <li key={`${index}:${reason}`} data-reason>
              {reason}
            </li>
          ))}
        </ul>
      ) : null}
      {children}
    </li>
  );
}

const asText = (value: unknown): string | undefined => (typeof value === "string" ? value : undefined);

function RowEditorView({ props, bindings, emit }: Ctx<"RowEditor">) {
  const [open, setOpen] = useState(false);
  const [sku, setSku] = useBoundProp<string>(asText(props.sku), bindings?.sku);
  const [cases, setCases] = useBoundProp<string>(asText(props.cases), bindings?.cases);
  const [unitsPerCase, setUnitsPerCase] = useBoundProp<string>(
    asText(props.unitsPerCase),
    bindings?.unitsPerCase,
  );
  const toggleRef = useRef<HTMLButtonElement>(null);
  const casesRef = useRef<HTMLInputElement>(null);
  const formId = useId();

  useEffect(() => {
    if (open) casesRef.current?.focus();
  }, [open]);

  const resetDrafts = () => {
    setSku(props.current.sku);
    setCases(props.current.cases);
    setUnitsPerCase(props.current.units_per_case);
  };

  const openEditor = () => {
    resetDrafts();
    setOpen(true);
  };

  const cancel = () => {
    resetDrafts();
    setOpen(false);
    toggleRef.current?.focus();
  };

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    emit("save");
    setOpen(false);
  };

  const revert = () => {
    setOpen(false);
    emit("revert");
  };

  return (
    <>
      <div className="row-actions">
        {props.edited && !open ? (
          <button
            type="button"
            className="btn btn-ghost btn-sm row-revert"
            title="Drop the edits and judge this row on the file's values again"
            onClick={revert}
          >
            <UndoIcon />
            Revert
            <span className="sr-only"> row {props.row}</span>
          </button>
        ) : null}
        <button
          ref={toggleRef}
          type="button"
          className="btn btn-ghost btn-sm row-edit-toggle"
          aria-expanded={open}
          aria-controls={open ? formId : undefined}
          onClick={open ? cancel : openEditor}
        >
          {open ? <CloseIcon /> : <PencilIcon />}
          {open ? "Close" : "Edit"}
          <span className="sr-only"> row {props.row}</span>
        </button>
      </div>
      {open ? (
        <form
          id={formId}
          className="row-editor"
          aria-label={`Edit row ${props.row}`}
          onSubmit={submit}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              event.preventDefault();
              cancel();
            }
          }}
        >
          <label className="field">
            <span>SKU</span>
            <input
              data-field="sku"
              value={sku ?? ""}
              maxLength={1000}
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => setSku(event.target.value)}
            />
          </label>
          <label className="field">
            <span>Cases</span>
            <input
              ref={casesRef}
              data-field="cases"
              value={cases ?? ""}
              maxLength={1000}
              inputMode="numeric"
              autoComplete="off"
              onChange={(event) => setCases(event.target.value)}
            />
          </label>
          <label className="field">
            <span>Units per case</span>
            <input
              data-field="units_per_case"
              value={unitsPerCase ?? ""}
              maxLength={1000}
              inputMode="numeric"
              autoComplete="off"
              onChange={(event) => setUnitsPerCase(event.target.value)}
            />
          </label>
          <div className="row-editor-actions">
            <button type="submit" className="btn btn-primary btn-sm">
              Apply edit
            </button>
            <button type="button" className="btn btn-ghost btn-sm" onClick={cancel}>
              Cancel
            </button>
          </div>
          <p className="row-editor-hint">
            Overrides this row for review and export. The uploaded file is never changed.
          </p>
        </form>
      ) : null}
    </>
  );
}

function ShowMoreView({ props, emit }: Ctx<"ShowMore">) {
  return (
    <li className="show-more">
      <button type="button" className="btn btn-ghost" onClick={() => emit("press")}>
        Show {formatCount(props.step)} more
        <span className="muted"> · {formatCount(props.remaining)} hidden</span>
      </button>
    </li>
  );
}

export const { registry, handlers } = defineRegistry(reviewCatalog, {
  components: {
    ReviewLayout: (ctx) => <ReviewLayoutView {...ctx} />,
    Summary: (ctx) => <SummaryView {...ctx} />,
    RowSection: (ctx) => <RowSectionView {...ctx} />,
    RowCard: (ctx) => <RowCardView {...ctx} />,
    RowEditor: (ctx) => <RowEditorView {...ctx} />,
    ShowMore: (ctx) => <ShowMoreView {...ctx} />,
  },
  actions: {
    edit_row: async (params, setState) => {
      const edit = EditRowParams.safeParse(params);
      if (!edit.success) {
        console.warn("edit_row: ignored invalid params", edit.error.issues);
        return;
      }
      setState((previous) => withRowEdit(previous, edit.data));
    },
    revert_row: async (params, setState) => {
      const parsed = RevertRowParams.safeParse(params);
      if (!parsed.success) {
        console.warn("revert_row: ignored invalid params", parsed.error.issues);
        return;
      }
      setState((previous) => withoutRowEdit(previous, parsed.data.row));
    },
    show_more: async (params, setState) => {
      const parsed = ShowMoreParams.safeParse(params);
      if (!parsed.success) return;
      setState((previous) => withMoreRows(previous, parsed.data.section));
    },
  },
});

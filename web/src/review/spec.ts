import { validateSpec, type Spec, type UIElement } from "@json-render/core";
import { z } from "zod";
import type { ProcessResult, ResultRow } from "../engine/engine";
import type { Cells } from "../types";
import { reviewCatalog, type SectionKindValue } from "./catalog";
import { PAGE_SIZE, type ReviewModel } from "./model";

/**
 * Builds the json-render spec for the review layout from an engine result,
 * and validates it before it may be rendered.
 */

export interface BuildContext {
  filename: string | null;
  instructions: number;
  limits: ReviewModel["limits"];
  /** File text of every row, captured before any edit. */
  baseline: ReadonlyMap<number, Cells>;
}

const SECTION_COPY: Record<SectionKindValue, { title: string; description: string }> = {
  rejected: {
    title: "Rejected rows",
    description: "Every reason is listed. Edit a row to correct it; the file stays untouched.",
  },
  accepted: {
    title: "Accepted rows",
    description: "Ready for the inventory feed with normalized SKU and units.",
  },
  all: {
    title: "All rows",
    description: "File order (the recipe has no ordering step).",
  },
};

const draftPath = (row: number, field: string) => `/drafts/r${row}/${field}`;

export function buildReviewSpec(result: ProcessResult, context: BuildContext): Spec {
  const elements: Record<string, UIElement> = {};
  const drafts: Record<string, Cells> = {};
  const edited = new Set(result.edited);

  const addRow = (row: ResultRow): string => {
    const id = `row-${row.row}`;
    const editorId = `${id}-editor`;
    const isEdited = edited.has(row.row);
    elements[id] = {
      type: "RowCard",
      props: {
        row: row.row,
        disposition: row.disposition,
        original: { ...row.original },
        normalized: { ...row.normalized },
        reasons: [...row.reasons],
        edited: isEdited,
        file: isEdited ? { ...(context.baseline.get(row.row) ?? row.original) } : null,
      },
      children: [editorId],
    };
    elements[editorId] = {
      type: "RowEditor",
      props: {
        row: row.row,
        current: { ...row.original },
        edited: isEdited,
        sku: { $bindState: draftPath(row.row, "sku") },
        cases: { $bindState: draftPath(row.row, "cases") },
        unitsPerCase: { $bindState: draftPath(row.row, "units_per_case") },
      },
      children: [],
      on: {
        save: {
          action: "edit_row",
          params: {
            row: row.row,
            sku: { $state: draftPath(row.row, "sku") },
            cases: { $state: draftPath(row.row, "cases") },
            units_per_case: { $state: draftPath(row.row, "units_per_case") },
          },
        },
        revert: { action: "revert_row", params: { row: row.row } },
      },
    };
    drafts[`r${row.row}`] = { ...row.original };
    return id;
  };

  const addSection = (kind: SectionKindValue, rows: ResultRow[]): string => {
    const id = `section-${kind}`;
    const limit = context.limits[kind];
    const shown = rows.slice(0, limit);
    const children = shown.map(addRow);
    const remaining = rows.length - shown.length;
    if (remaining > 0) {
      const moreId = `more-${kind}`;
      elements[moreId] = {
        type: "ShowMore",
        props: { section: kind, remaining, step: Math.min(PAGE_SIZE, remaining) },
        children: [],
        on: { press: { action: "show_more", params: { section: kind } } },
      };
      children.push(moreId);
    }
    elements[id] = {
      type: "RowSection",
      props: {
        kind,
        title: SECTION_COPY[kind].title,
        description: SECTION_COPY[kind].description,
        total: rows.length,
        shown: shown.length,
      },
      children,
    };
    return id;
  };

  const rejected = result.rows.filter((row) => row.disposition === "rejected");
  const accepted = result.rows.filter((row) => row.disposition === "accepted");

  let sections: string[];
  if (result.order === "rejected_first") {
    sections = [addSection("rejected", rejected), addSection("accepted", accepted)];
  } else if (result.order === "rejected_last") {
    sections = [addSection("accepted", accepted), addSection("rejected", rejected)];
  } else {
    sections = [addSection("all", result.rows)];
  }

  elements.summary = {
    type: "Summary",
    props: {
      accepted: result.accepted,
      rejected: result.rejected,
      totalUnits: result.total_units,
      unitsOverflow: result.total_units_overflow,
      rows: result.rows.length,
      blankRows: result.blank_rows,
      edited: result.edited.length,
    },
    children: [],
  };
  elements.review = {
    type: "ReviewLayout",
    props: {
      filename: context.filename,
      order: result.order,
      instructions: context.instructions,
    },
    children: ["summary", ...sections],
  };

  return { root: "review", elements, state: { drafts } };
}

export type SpecCheck = { ok: true; spec: Spec } | { ok: false; issues: string[] };

const actionNames = new Set(reviewCatalog.actionNames);
const components = reviewCatalog.data.components as Record<
  string,
  { props: z.ZodType } | undefined
>;

/**
 * Validates a spec before rendering:
 * 1. the catalog's own Zod spec schema (`catalog.validate`),
 * 2. json-render's structural checks (`validateSpec`: root, children, orphans),
 * 3. every element's props against its component's strict Zod schema, known
 *    component types only, and event bindings that name catalog actions.
 */
export function validateReviewSpec(spec: unknown): SpecCheck {
  const parsed = reviewCatalog.validate(spec);
  if (!parsed.success) {
    return {
      ok: false,
      issues: parsed.error ? [z.prettifyError(parsed.error)] : ["Spec does not match the catalog."],
    };
  }

  const candidate = spec as Spec;
  const issues: string[] = [];

  const structure = validateSpec(candidate, { checkOrphans: true });
  for (const issue of structure.issues) {
    if (issue.severity === "error") issues.push(issue.message);
  }

  for (const [key, element] of Object.entries(candidate.elements)) {
    const definition = components[element.type];
    if (!definition) {
      issues.push(`Element "${key}" uses unknown component "${element.type}".`);
      continue;
    }
    const props = definition.props.safeParse(element.props);
    if (!props.success) {
      issues.push(`Element "${key}" (${element.type}): ${z.prettifyError(props.error)}`);
    }
    for (const [event, binding] of Object.entries(element.on ?? {})) {
      const bindings = Array.isArray(binding) ? binding : [binding];
      for (const { action } of bindings) {
        if (!actionNames.has(action)) {
          issues.push(`Element "${key}" binds "${event}" to unknown action "${action}".`);
        }
      }
    }
  }

  return issues.length > 0 ? { ok: false, issues } : { ok: true, spec: candidate };
}

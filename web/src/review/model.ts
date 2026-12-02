import { z } from "zod";
import { FIELDS, type Cells, type Edits, type RowEdit } from "../types";
import type { EditRowParamsValue, SectionKindValue } from "./catalog";

/**
 * State owned by the app and changed by the catalog's actions (`edit_row`,
 * `show_more`). Actions receive it as a plain record, as json-render's
 * `defineRegistry` handlers do, so every read goes through a schema.
 */

export const PAGE_SIZE = 100;

export type ReviewModel = {
  edits: Edits;
  limits: Record<SectionKindValue, number>;
  /** Row changed by the latest edit; drives the move animation. */
  lastEdited: number | null;
};

const RowEditSchema = z.object({
  sku: z.string().optional(),
  cases: z.string().optional(),
  units_per_case: z.string().optional(),
});
const EditsSchema = z.record(z.string().regex(/^\d+$/), RowEditSchema);
const Limit = z.number().int().positive();
const LimitsSchema = z.object({ rejected: Limit, accepted: Limit, all: Limit });

export function initialReviewModel(): ReviewModel {
  return {
    edits: {},
    limits: { rejected: PAGE_SIZE, accepted: PAGE_SIZE, all: PAGE_SIZE },
    lastEdited: null,
  };
}

export function readReviewModel(state: Record<string, unknown>, fallback: ReviewModel): ReviewModel {
  const edits = EditsSchema.safeParse(state.edits);
  const limits = LimitsSchema.safeParse(state.limits);
  const lastEdited = z.number().int().nullable().safeParse(state.lastEdited ?? null);
  return {
    edits: edits.success ? edits.data : fallback.edits,
    limits: limits.success ? limits.data : fallback.limits,
    lastEdited: lastEdited.success ? lastEdited.data : null,
  };
}

/** `edit_row`: replace the row's overrides with the submitted texts. */
export function withRowEdit(
  state: Record<string, unknown>,
  edit: EditRowParamsValue,
): Record<string, unknown> {
  const parsed = EditsSchema.safeParse(state.edits);
  const edits: Edits = parsed.success ? parsed.data : {};
  return {
    ...state,
    edits: {
      ...edits,
      [String(edit.row)]: {
        sku: edit.sku,
        cases: edit.cases,
        units_per_case: edit.units_per_case,
      },
    },
    lastEdited: edit.row,
  };
}

/** `revert_row`: drop the row's overrides so the file's own text applies again. */
export function withoutRowEdit(state: Record<string, unknown>, row: number): Record<string, unknown> {
  const parsed = EditsSchema.safeParse(state.edits);
  const edits = Object.fromEntries(
    Object.entries(parsed.success ? parsed.data : {}).filter(([key]) => key !== String(row)),
  );
  return { ...state, edits, lastEdited: row };
}

/** `show_more`: reveal another page of rows in one section. */
export function withMoreRows(
  state: Record<string, unknown>,
  section: SectionKindValue,
): Record<string, unknown> {
  const parsed = LimitsSchema.safeParse(state.limits);
  const limits = parsed.success ? parsed.data : initialReviewModel().limits;
  return {
    ...state,
    limits: { ...limits, [section]: limits[section] + PAGE_SIZE },
    lastEdited: null,
  };
}

/**
 * Drops overrides equal to the file's own text so that an unchanged field
 * (or a value typed back to the original) is not reported as an edit.
 */
export function normalizeEdits(edits: Edits, baseline: ReadonlyMap<number, Cells>): Edits {
  const out: Edits = {};
  for (const [row, edit] of Object.entries(edits)) {
    const file = baseline.get(Number(row));
    const kept: RowEdit = {};
    for (const field of FIELDS) {
      const value = edit[field];
      if (value === undefined) continue;
      if (file && file[field] === value) continue;
      kept[field] = value;
    }
    if (Object.keys(kept).length > 0) out[row] = kept;
  }
  return out;
}

export function countEditedRows(edits: Edits): number {
  return Object.keys(edits).length;
}

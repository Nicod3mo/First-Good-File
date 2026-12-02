import { defineCatalog } from "@json-render/core";
import { schema } from "@json-render/react/schema";
import { z } from "zod";

/**
 * The json-render catalog for the review layout. Every element the app
 * renders is described here with a Zod props schema; the spec built from the
 * engine result is validated against these schemas before it is rendered.
 */

const RowNumber = z.number().int().min(2);
const Count = z.number().int().nonnegative();

const CellTexts = z.strictObject({
  sku: z.string(),
  cases: z.string(),
  units_per_case: z.string(),
});

const NormalizedValues = z.strictObject({
  sku: z.string().nullable(),
  cases: z.number().nullable(),
  units_per_case: z.number().nullable(),
  units: z.number().nullable(),
});

/** Two-way binding into the renderer's state (`/drafts/r<row>/<field>`). */
const DraftBinding = z.strictObject({
  $bindState: z.string().regex(/^\/drafts\/r\d+\/(sku|cases|units_per_case)$/),
});

/** Before rendering this is a binding; components receive the resolved text. */
const DraftText = z.union([z.string(), DraftBinding]).nullable();

export const SectionKind = z.enum(["rejected", "accepted", "all"]);
export type SectionKindValue = z.infer<typeof SectionKind>;

export const OrderKind = z.enum(["rejected_first", "rejected_last", "file"]);

export const EditRowParams = z.strictObject({
  row: RowNumber,
  sku: z.string().max(1000),
  cases: z.string().max(1000),
  units_per_case: z.string().max(1000),
});
export type EditRowParamsValue = z.infer<typeof EditRowParams>;

export const RevertRowParams = z.strictObject({ row: RowNumber });

export const ShowMoreParams = z.strictObject({ section: SectionKind });

export const reviewCatalog = defineCatalog(schema, {
  components: {
    ReviewLayout: {
      props: z.strictObject({
        filename: z.string().nullable(),
        order: OrderKind,
        instructions: Count,
      }),
      slots: ["default"],
      description: "Review container: the summary followed by the row sections in result order.",
    },
    Summary: {
      props: z.strictObject({
        accepted: Count,
        rejected: Count,
        totalUnits: z.number().nonnegative().nullable(),
        unitsOverflow: z.boolean(),
        rows: Count,
        blankRows: Count,
        edited: Count,
      }),
      description: "Accepted and rejected counts and the total units of accepted rows.",
    },
    RowSection: {
      props: z.strictObject({
        kind: SectionKind,
        title: z.string().min(1),
        description: z.string(),
        total: Count,
        shown: Count,
      }),
      slots: ["default"],
      description: "A list of rows sharing a disposition (or all rows in file order).",
    },
    RowCard: {
      props: z.strictObject({
        row: RowNumber,
        disposition: z.enum(["accepted", "rejected"]),
        original: CellTexts,
        normalized: NormalizedValues,
        reasons: z.array(z.string().min(1)),
        edited: z.boolean(),
        file: CellTexts.nullable(),
      }),
      slots: ["default"],
      description:
        "One spreadsheet row: row number, original and normalized values, disposition and every reason.",
    },
    RowEditor: {
      props: z.strictObject({
        row: RowNumber,
        current: CellTexts,
        edited: z.boolean(),
        sku: DraftText,
        cases: DraftText,
        unitsPerCase: DraftText,
      }),
      description:
        "Inline edit control for the row's SKU, cases and units per case. Emits `save`, and `revert` for an edited row.",
    },
    ShowMore: {
      props: z.strictObject({
        section: SectionKind,
        remaining: z.number().int().positive(),
        step: z.number().int().positive(),
      }),
      description: "Reveals more rows of a long section. Emits `press`.",
    },
  },
  actions: {
    edit_row: {
      params: EditRowParams,
      description:
        "Override the bound cell text of one row (the uploaded file is never changed) and re-run the recipe.",
    },
    revert_row: {
      params: RevertRowParams,
      description: "Drop one row's edits so it is judged on the file's own text again.",
    },
    show_more: {
      params: ShowMoreParams,
      description: "Show more rows in a section.",
    },
  },
});

export type ReviewCatalog = typeof reviewCatalog;

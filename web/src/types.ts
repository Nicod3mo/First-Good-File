import { z } from "zod";

/** The three logical fields an analyst binds to CSV headers. */
export const FIELDS = ["sku", "cases", "units_per_case"] as const;
export type Field = (typeof FIELDS)[number];

export const FIELD_LABELS: Record<Field, string> = {
  sku: "SKU",
  cases: "Cases",
  units_per_case: "Units per case",
};

export const RECIPE_VERSION = "first-good-file.recipe.v1";

/** Used only when the server's demo recipe is unavailable. */
export const DEFAULT_INSTRUCTIONS = [
  "strip SKU- from SKU",
  "multiply cases by units per case",
  "reject duplicate SKUs",
  "show rejected rows first",
];

export const BindingsSchema = z.object({
  sku: z.string(),
  cases: z.string(),
  units_per_case: z.string(),
});
export type Bindings = z.infer<typeof BindingsSchema>;

/** Steps are validated by the Go server; the client only needs their shape. */
export const StepSchema = z.looseObject({ op: z.string() });
export type Step = z.infer<typeof StepSchema>;

export const RecipeSchema = z.object({
  version: z.literal(RECIPE_VERSION),
  bindings: BindingsSchema,
  instructions: z.array(z.string()),
  steps: z.array(StepSchema),
});
export type Recipe = z.infer<typeof RecipeSchema>;

export const GrammarEntrySchema = z.object({
  form: z.string(),
  example: z.string(),
  description: z.string().optional(),
});
export type GrammarEntry = z.infer<typeof GrammarEntrySchema>;

export const CapabilitiesSchema = z.object({
  grammar: z.array(GrammarEntrySchema),
  ai: z.boolean(),
  recipe_version: z.string(),
});
export type Capabilities = z.infer<typeof CapabilitiesSchema>;

export const DemoSchema = z.object({
  filename: z.string(),
  csv: z.string(),
  recipe: RecipeSchema,
});
export type Demo = z.infer<typeof DemoSchema>;

export const AiPreviewSchema = z.object({
  instructions: z.array(z.string()),
  steps: z.array(StepSchema),
});
export type AiPreview = z.infer<typeof AiPreviewSchema>;

/** Supported-form entries may arrive as objects (grammar) or plain strings. */
const SupportedEntrySchema = z.union([
  GrammarEntrySchema,
  z.string().transform((form) => ({ form, example: "" })),
]);

export const ApiErrorBodySchema = z.object({
  error: z.looseObject({
    code: z.string(),
    message: z.string(),
    line: z.number().int().optional(),
    instruction: z.string().optional(),
    supported: z.array(SupportedEntrySchema).optional(),
  }),
});

export interface ApiError {
  status: number;
  code: string;
  message: string;
  line?: number;
  instruction?: string;
  supported?: GrammarEntry[];
}

/** Cell overrides keyed by spreadsheet row number. The file itself never changes. */
export type RowEdit = Partial<Record<Field, string>>;
export type Edits = Record<string, RowEdit>;

export type Cells = Record<Field, string>;

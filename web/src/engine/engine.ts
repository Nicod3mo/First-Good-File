import init, {
  export_csv as wasmExportCsv,
  inspect as wasmInspect,
  process as wasmProcess,
} from "first-good-file-engine";
import { z } from "zod";
import { BindingsSchema, type Edits, type Recipe } from "../types";

/**
 * Typed wrapper around the Rust/WASM engine. Every engine export takes and
 * returns JSON strings; this module parses the envelopes into typed results
 * so the rest of the app never touches raw JSON.
 */

const EngineErrorSchema = z.object({
  ok: z.literal(false),
  error: z.object({ code: z.string(), message: z.string() }),
});

export interface EngineError {
  code: string;
  message: string;
}

export type EngineOutcome<T> =
  | { ok: true; value: T }
  | { ok: false; error: EngineError };

const OptionalHeader = z.string().nullish();

const InspectSchema = z.object({
  ok: z.literal(true),
  headers: z.array(z.string()),
  rows: z.number().int().nonnegative(),
  blank_rows: z.number().int().nonnegative().default(0),
  /** The separator the engine found: ",", ";" or a tab. */
  delimiter: z.string().default(","),
  suggested: z
    .object({
      sku: OptionalHeader,
      cases: OptionalHeader,
      units_per_case: OptionalHeader,
    })
    .nullish(),
});
export type InspectResult = z.infer<typeof InspectSchema>;

const CellsSchema = z.object({
  sku: z.string(),
  cases: z.string(),
  units_per_case: z.string(),
});

const NormalizedSchema = z.object({
  sku: z.string().nullable(),
  cases: z.number().nullable(),
  units_per_case: z.number().nullable(),
  units: z.number().nullable(),
});

const ResultRowSchema = z.object({
  row: z.number().int(),
  disposition: z.enum(["accepted", "rejected"]),
  original: CellsSchema,
  normalized: NormalizedSchema,
  reasons: z.array(z.string()),
});
export type ResultRow = z.infer<typeof ResultRowSchema>;

const ProcessSchema = z.object({
  ok: z.literal(true),
  headers: z.array(z.string()),
  bindings: BindingsSchema,
  rows: z.array(ResultRowSchema),
  accepted: z.number().int().nonnegative(),
  rejected: z.number().int().nonnegative(),
  total_units: z.number().nullable(),
  total_units_overflow: z.boolean().default(false),
  order: z.enum(["rejected_first", "rejected_last", "file"]),
  edited: z.array(z.number().int()),
  blank_rows: z.number().int().nonnegative().default(0),
});
export type ProcessResult = z.infer<typeof ProcessSchema>;

const ExportSchema = z.object({
  ok: z.literal(true),
  filename: z.string(),
  csv: z.string(),
});
export type ExportResult = z.infer<typeof ExportSchema>;

export type ExportKind = "accepted" | "rejected";

let ready: Promise<void> | null = null;

/** Loads and instantiates the WASM module once. */
export function loadEngine(): Promise<void> {
  if (!ready) {
    ready = init().then(
      () => undefined,
      (err: unknown) => {
        ready = null;
        throw err;
      },
    );
  }
  return ready;
}

function decode<T>(raw: () => string, schema: z.ZodType<T>): EngineOutcome<T> {
  let text: string;
  try {
    text = raw();
  } catch (err) {
    return {
      ok: false,
      error: { code: "engine_failure", message: errorMessage(err) },
    };
  }
  let json: unknown;
  try {
    json = JSON.parse(text);
  } catch {
    return {
      ok: false,
      error: { code: "engine_protocol", message: "The engine returned invalid JSON." },
    };
  }
  const failure = EngineErrorSchema.safeParse(json);
  if (failure.success) return { ok: false, error: failure.data.error };
  const parsed = schema.safeParse(json);
  if (!parsed.success) {
    return {
      ok: false,
      error: {
        code: "engine_protocol",
        message: `Unexpected engine response: ${z.prettifyError(parsed.error)}`,
      },
    };
  }
  return { ok: true, value: parsed.data };
}

export function inspectCsv(csv: string): EngineOutcome<InspectResult> {
  return decode(() => wasmInspect(csv), InspectSchema);
}

export function processCsv(
  csv: string,
  recipe: Recipe,
  edits: Edits,
): EngineOutcome<ProcessResult> {
  return decode(
    () => wasmProcess(csv, JSON.stringify(recipe), JSON.stringify(edits)),
    ProcessSchema,
  );
}

export function exportCsv(
  csv: string,
  recipe: Recipe,
  edits: Edits,
  which: ExportKind,
): EngineOutcome<ExportResult> {
  return decode(
    () => wasmExportCsv(csv, JSON.stringify(recipe), JSON.stringify(edits), which),
    ExportSchema,
  );
}

export function errorMessage(err: unknown): string {
  if (err instanceof Error) return err.message;
  return String(err);
}

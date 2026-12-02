import { z } from "zod";
import {
  AiPreviewSchema,
  ApiErrorBodySchema,
  BindingsSchema,
  CapabilitiesSchema,
  DemoSchema,
  RecipeSchema,
  type AiPreview,
  type ApiError,
  type Bindings,
  type Capabilities,
  type Demo,
  type Recipe,
} from "./types";

/**
 * Client for the Go server's small JSON API. Only instructions, bindings,
 * header names and recipes are ever sent; the CSV stays in the browser.
 */

export type ApiResult<T> = { ok: true; value: T } | { ok: false; error: ApiError };

/** Request bodies are capped at 64 KiB by the server; keep well below it. */
const MAX_HEADERS_BYTES = 32 * 1024;

const utf8 = new TextEncoder();

/** Size on the wire: the server counts UTF-8 bytes, not UTF-16 code units. */
const byteLength = (text: string) => utf8.encode(text).length;

/** Characters as the server and engine count them (code points). */
const charLength = (text: string) => Array.from(text).length;

async function call<T>(
  path: string,
  schema: z.ZodType<T>,
  init?: { method: "POST"; body: unknown },
): Promise<ApiResult<T>> {
  let response: Response;
  try {
    response = await fetch(path, {
      method: init?.method ?? "GET",
      headers: init ? { "Content-Type": "application/json" } : undefined,
      body: init ? JSON.stringify(init.body) : undefined,
      cache: "no-store",
    });
  } catch {
    return {
      ok: false,
      error: { status: 0, code: "network", message: "Could not reach the server." },
    };
  }

  let json: unknown = null;
  try {
    json = await response.json();
  } catch {
    // Fall through: handled below with a generic message.
  }

  if (!response.ok) {
    const parsed = ApiErrorBodySchema.safeParse(json);
    if (parsed.success) {
      const { code, message, line, instruction, supported } = parsed.data.error;
      return {
        ok: false,
        error: { status: response.status, code, message, line, instruction, supported },
      };
    }
    return {
      ok: false,
      error: {
        status: response.status,
        code: "http_error",
        message: `The server answered ${response.status}.`,
      },
    };
  }

  const parsed = schema.safeParse(json);
  if (!parsed.success) {
    return {
      ok: false,
      error: {
        status: response.status,
        code: "bad_response",
        message: "The server sent an unexpected response.",
      },
    };
  }
  return { ok: true, value: parsed.data };
}

/** Sends all header names when they fit; otherwise only the bound ones. */
export function headersForRequest(headers: string[], bindings: Bindings): string[] {
  if (byteLength(JSON.stringify(headers)) <= MAX_HEADERS_BYTES) return headers;
  return [...new Set([bindings.sku, bindings.cases, bindings.units_per_case])];
}

export function getCapabilities(): Promise<ApiResult<Capabilities>> {
  return call("/api/capabilities", CapabilitiesSchema);
}

export function getDemo(): Promise<ApiResult<Demo>> {
  return call("/api/demo", DemoSchema);
}

const RecipeEnvelope = z.object({ recipe: RecipeSchema });

/** `headers: null` omits the header check (no file loaded yet). */
export async function compileInstructions(
  instructions: string[],
  bindings: Bindings,
  headers: string[] | null,
): Promise<ApiResult<Recipe>> {
  const body: Record<string, unknown> = { instructions, bindings };
  if (headers) body.headers = headersForRequest(headers, bindings);
  const result = await call("/api/instructions", RecipeEnvelope, { method: "POST", body });
  return result.ok ? { ok: true, value: result.value.recipe } : result;
}

export async function validateRecipe(
  recipe: unknown,
  headers: string[] | null,
): Promise<ApiResult<Recipe>> {
  const body: Record<string, unknown> = { recipe };
  if (headers) {
    const bound = BindingsSchema.safeParse(
      typeof recipe === "object" && recipe !== null && "bindings" in recipe
        ? recipe.bindings
        : undefined,
    );
    body.headers = bound.success ? headersForRequest(headers, bound.data) : headers;
  }
  const result = await call("/api/recipes/validate", RecipeEnvelope, { method: "POST", body });
  return result.ok ? { ok: true, value: result.value.recipe } : result;
}

const PreviewEnvelope = z.object({ preview: AiPreviewSchema });

/** Column names only (bindings are limited to 128 characters anyway). */
function columnsForAi(headers: string[]): string[] {
  const columns: string[] = [];
  let size = 0;
  for (const header of headers) {
    if (header.length === 0 || charLength(header) > 128) continue;
    size += byteLength(JSON.stringify(header)) + 1;
    if (size > MAX_HEADERS_BYTES) break;
    columns.push(header);
  }
  return columns;
}

export async function previewAiPlan(
  instruction: string,
  headers: string[],
): Promise<ApiResult<AiPreview>> {
  const result = await call("/api/instructions/ai", PreviewEnvelope, {
    method: "POST",
    body: { instruction, columns: columnsForAi(headers) },
  });
  return result.ok ? { ok: true, value: result.value.preview } : result;
}

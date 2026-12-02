/**
 * Reading the files a user picks or drops: what kind of file each one is,
 * and its text. Everything happens in the browser; nothing is uploaded.
 */

export type FileKind = "csv" | "recipe" | "workbook" | "other";

/** The text encodings a CSV is read in. */
export type Encoding = "UTF-8" | "UTF-16" | "Windows-1252";

export type TextResult = { ok: true; text: string; encoding: Encoding } | { ok: false; message: string };

const CSV_EXTENSIONS = new Set(["csv", "tsv", "tab", "txt"]);
const WORKBOOK_EXTENSIONS = new Set(["xlsx", "xlsm", "xlsb", "xltx", "xls", "ods", "numbers"]);
const TEXT_TYPES = new Set(["text/csv", "text/plain", "text/tab-separated-values"]);

const SAVE_AS_CSV = "Save or export the sheet as “CSV UTF-8” in your spreadsheet app, then load that file.";

const extension = (name: string) => /\.([^./\\]+)$/.exec(name)?.[1]?.toLowerCase() ?? "";

/**
 * Judges a file by its name and type. A CSV's content is checked again when
 * it is read (see decodeCsv), so a workbook renamed to .csv is still caught.
 */
export function fileKind(file: File): FileKind {
  const ext = extension(file.name);
  const type = file.type.toLowerCase();
  if (CSV_EXTENSIONS.has(ext)) return "csv";
  if (ext === "json" || type === "application/json") return "recipe";
  if (
    WORKBOOK_EXTENSIONS.has(ext) ||
    type.includes("spreadsheetml") ||
    type.includes("opendocument.spreadsheet") ||
    type === "application/vnd.ms-excel"
  ) {
    return "workbook";
  }
  if (TEXT_TYPES.has(type) || (ext === "" && type === "")) return "csv";
  return "other";
}

export function workbookMessage(name: string): string {
  return `${name} is a spreadsheet workbook, not a CSV. ${SAVE_AS_CSV}`;
}

export function otherFileMessage(name: string): string {
  return `${name} is not a CSV or a recipe. Drop a CSV file, or a recipe .json saved from this app.`;
}

const startsWith = (bytes: Uint8Array, prefix: readonly number[]) =>
  bytes.length >= prefix.length && prefix.every((byte, index) => bytes[index] === byte);

/** Zip (.xlsx, .ods, .numbers) and the old binary Excel format (.xls). */
const ZIP = [0x50, 0x4b, 0x03, 0x04] as const;
const OLE = [0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1] as const;
const UTF8_BOM = [0xef, 0xbb, 0xbf] as const;

/**
 * Decodes a CSV the ways spreadsheet apps save one: UTF-8, with or without a
 * byte order mark; UTF-16 with a byte order mark ("Unicode text"); and, for a
 * file without a byte order mark that is not valid UTF-8, Windows-1252, which
 * Excel on Western-European Windows writes for plain "CSV". Workbooks and
 * other binary files are refused with a hint. A byte order mark is dropped
 * from the text.
 */
export function decodeCsv(name: string, bytes: Uint8Array): TextResult {
  if (startsWith(bytes, ZIP) || startsWith(bytes, OLE)) {
    return { ok: false, message: workbookMessage(name) };
  }
  if (startsWith(bytes, [0xff, 0xfe]) || startsWith(bytes, [0xfe, 0xff])) {
    const label = bytes[0] === 0xff ? "utf-16le" : "utf-16be";
    try {
      return { ok: true, text: new TextDecoder(label, { fatal: true }).decode(bytes), encoding: "UTF-16" };
    } catch {
      return { ok: false, message: `${name} starts like UTF-16 text but is not valid UTF-16. ${SAVE_AS_CSV}` };
    }
  }
  if (bytes.subarray(0, 8192).includes(0)) {
    return { ok: false, message: `${name} is not a text file. ${SAVE_AS_CSV}` };
  }
  // A UTF-8 byte order mark settles the encoding: a damaged byte becomes "�"
  // instead of every accent in the file being read as Windows-1252.
  if (startsWith(bytes, UTF8_BOM)) {
    return { ok: true, text: new TextDecoder("utf-8").decode(bytes), encoding: "UTF-8" };
  }
  try {
    return { ok: true, text: new TextDecoder("utf-8", { fatal: true }).decode(bytes), encoding: "UTF-8" };
  } catch {
    return { ok: true, text: new TextDecoder("windows-1252").decode(bytes), encoding: "Windows-1252" };
  }
}

export async function readCsvFile(file: File): Promise<TextResult> {
  return decodeCsv(file.name, new Uint8Array(await file.arrayBuffer()));
}

/** Recipes are JSON files this app wrote, so they must be UTF-8. */
export async function readRecipeFile(file: File): Promise<TextResult> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  try {
    return { ok: true, text: new TextDecoder("utf-8", { fatal: true }).decode(bytes), encoding: "UTF-8" };
  } catch {
    return { ok: false, message: `${file.name} is not UTF-8 text, so it is not a recipe saved by this app.` };
  }
}

import type { SetState } from "@json-render/react";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import {
  compileInstructions,
  getCapabilities,
  getDemo,
  previewAiPlan,
  validateRecipe,
  type ApiResult,
} from "./api";
import { AiPanel } from "./components/AiPanel";
import { BindingPanel } from "./components/BindingPanel";
import { ExportPanel } from "./components/ExportPanel";
import { InstructionPanel } from "./components/InstructionPanel";
import { LogoMark } from "./components/icons";
import { formatRecipe, RecipePanel } from "./components/RecipePanel";
import { ReviewPanel, ReviewPlaceholder, type PendingFlip } from "./components/ReviewPanel";
import { SourcePanel, type LoadedSource } from "./components/SourcePanel";
import { downloadText } from "./download";
import {
  errorMessage,
  exportCsv,
  inspectCsv,
  loadEngine,
  processCsv,
  type ExportKind,
  type InspectResult,
} from "./engine/engine";
import {
  fileKind,
  otherFileMessage,
  readCsvFile,
  readRecipeFile,
  workbookMessage,
  type TextResult,
} from "./files";
import { captureRows, type FlipOutcome } from "./review/flip";
import { handlers } from "./review/registry";
import {
  countEditedRows,
  initialReviewModel,
  normalizeEdits,
  readReviewModel,
  type ReviewModel,
} from "./review/model";
import { buildReviewSpec, validateReviewSpec } from "./review/spec";
import {
  DEFAULT_INSTRUCTIONS,
  FIELDS,
  FIELD_LABELS,
  type AiPreview,
  type ApiError,
  type Bindings,
  type Capabilities,
  type Cells,
  type Demo,
  type Field,
  type Recipe,
} from "./types";

const MAX_CSV_BYTES = 5 * 1024 * 1024;

type EngineState = { status: "loading" } | { status: "ready" } | { status: "error"; message: string };
/** The request in flight that changes the file or the recipe (AI previews are tracked apart). */
type Busy = null | "demo" | "csv" | "instructions" | "bindings" | "recipe" | "ai-apply";

const STILL_LOADING = "A file is still loading. Pick or drop the next file once it has loaded.";

const distinct = (bindings: Bindings) =>
  new Set([bindings.sku, bindings.cases, bindings.units_per_case]).size === 3;

const sameBindings = (a: Bindings | null, b: Bindings | null) =>
  !!a && !!b && FIELDS.every((field) => a[field] === b[field]);

const utf8Length = (text: string) => new TextEncoder().encode(text).length;

const rowCount = (rows: number) => `${rows} row${rows === 1 ? "" : "s"}`;

/**
 * Keeps the current bindings when the new file has each of those headers
 * exactly once; else uses the engine's suggestions, then the first free
 * headers. A header name that heads two columns cannot be bound, so it is
 * chosen only when nothing else is left.
 */
function chooseBindings(inspected: InspectResult, preferred: Bindings | null): Bindings {
  const { headers } = inspected;
  const once = (header: string) => headers.indexOf(header) === headers.lastIndexOf(header);
  if (
    preferred &&
    distinct(preferred) &&
    FIELDS.every((field) => headers.includes(preferred[field]) && once(preferred[field]))
  ) {
    return preferred;
  }
  const used = new Set<string>();
  const chosen: Partial<Bindings> = {};
  for (const field of FIELDS) {
    const suggestion = inspected.suggested?.[field];
    if (suggestion && headers.includes(suggestion) && once(suggestion) && !used.has(suggestion)) {
      chosen[field] = suggestion;
      used.add(suggestion);
    }
  }
  for (const field of FIELDS) {
    if (chosen[field] === undefined) {
      const free =
        headers.find((header) => !used.has(header) && once(header)) ??
        headers.find((header) => !used.has(header)) ??
        headers[0] ??
        "";
      chosen[field] = free;
      used.add(free);
    }
  }
  return chosen as Bindings;
}

/** Instruction lines as typed; trailing blank lines dropped so line numbers stay true. */
function instructionLines(draft: string): string[] {
  const lines = draft.split(/\r?\n/);
  while (lines.length > 0 && lines[lines.length - 1]?.trim() === "") lines.pop();
  return lines;
}

const localError = (message: string, code = "client"): ApiError => ({ status: 0, code, message });

/** True while the user drags files (not text or links) over the page. */
const draggingFiles = (event: DragEvent) => event.dataTransfer?.types.includes("Files") ?? false;

export function App() {
  const [engine, setEngine] = useState<EngineState>({ status: "loading" });
  const [caps, setCaps] = useState<Capabilities | null>(null);
  const [bootError, setBootError] = useState<string | null>(null);
  const [source, setSource] = useState<LoadedSource | null>(null);
  const [recipe, setRecipe] = useState<Recipe | null>(null);
  const [bindings, setBindings] = useState<Bindings | null>(null);
  const [applied, setApplied] = useState<string[]>(DEFAULT_INSTRUCTIONS);
  const [draft, setDraft] = useState(DEFAULT_INSTRUCTIONS.join("\n"));
  const [busy, setBusy] = useState<Busy>(null);
  const [sourceError, setSourceError] = useState<string | null>(null);
  const [bindingError, setBindingError] = useState<string | null>(null);
  const [instructionError, setInstructionError] = useState<ApiError | null>(null);
  const [recipeError, setRecipeError] = useState<ApiError | null>(null);
  const [exportError, setExportError] = useState<string | null>(null);
  const [aiPreview, setAiPreview] = useState<AiPreview | null>(null);
  const [aiPlanning, setAiPlanning] = useState(false);
  const [aiError, setAiError] = useState<ApiError | null>(null);
  const [notice, setNotice] = useState("");
  const [model, setModel] = useState<ReviewModel>(initialReviewModel);
  const [generation, setGeneration] = useState(0);
  const [dropping, setDropping] = useState(false);

  const demoRef = useRef<Demo | null>(null);
  const recipeSeq = useRef(0);
  const aiSeq = useRef(0);
  const baselineRef = useRef<Map<number, Cells>>(new Map());
  const modelRef = useRef(model);
  const reviewRootRef = useRef<HTMLDivElement | null>(null);
  const pendingFlip = useRef<PendingFlip | null>(null);
  const dragDepth = useRef(0);

  const announce = useCallback((text: string) => {
    setNotice((previous) => (previous === text ? `${text} ` : text));
  }, []);

  /** Starts a fresh review: no edits, first page of each section, new renderer state. */
  const resetReview = useCallback(() => {
    const fresh = initialReviewModel();
    modelRef.current = fresh;
    setModel(fresh);
    baselineRef.current = new Map();
    pendingFlip.current = null;
    setGeneration((value) => value + 1);
  }, []);

  /**
   * Runs a recipe-producing request. A newer request (or a demo load)
   * supersedes it: its response is then ignored, and only the latest request
   * clears the busy state.
   */
  const latestRecipe = useCallback(async (kind: Busy, run: () => Promise<ApiResult<Recipe>>) => {
    const seq = ++recipeSeq.current;
    setBusy(kind);
    const result = await run();
    const current = seq === recipeSeq.current;
    if (current) setBusy(null);
    return { result, current };
  }, []);

  /** Cancels any pending recipe request without starting a new one. */
  const cancelRecipeRequests = useCallback(() => {
    recipeSeq.current += 1;
    setBusy(null);
  }, []);

  /** A new file drops the AI plan and ignores a preview still on its way: it named the old columns. */
  const dropAiPlan = useCallback(() => {
    aiSeq.current += 1;
    setAiPlanning(false);
    setAiPreview(null);
  }, []);

  // ---- json-render actions: the registry's handlers write through this setter ----

  const actionSetState = useCallback<SetState>((updater) => {
    const current = modelRef.current;
    const next = readReviewModel(updater(current), current);
    pendingFlip.current = {
      before: captureRows(reviewRootRef.current),
      row: next.lastEdited,
      at: performance.now(),
    };
    modelRef.current = next;
    setModel(next);
  }, []);

  const actionHandlers = useMemo(
    () => handlers(() => actionSetState, () => modelRef.current),
    [actionSetState],
  );

  // ---- loading data ----

  const loadDemo = useCallback(
    (demo: Demo) => {
      const inspected = inspectCsv(demo.csv);
      if (!inspected.ok) {
        setSourceError(`The demo file could not be read: ${inspected.error.message}`);
        return;
      }
      cancelRecipeRequests();
      setSource({
        name: demo.filename,
        text: demo.csv,
        headers: inspected.value.headers,
        rows: inspected.value.rows,
        blankRows: inspected.value.blank_rows,
        delimiter: inspected.value.delimiter,
        encoding: "UTF-8",
        kind: "demo",
      });
      setRecipe(demo.recipe);
      setBindings(demo.recipe.bindings);
      setApplied(demo.recipe.instructions);
      setDraft(demo.recipe.instructions.join("\n"));
      setSourceError(null);
      setBindingError(null);
      setInstructionError(null);
      setRecipeError(null);
      setExportError(null);
      dropAiPlan();
      resetReview();
      announce(`Loaded the demo: ${rowCount(inspected.value.rows)}.`);
    },
    [announce, resetReview, cancelRecipeRequests, dropAiPlan],
  );

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      const [engineResult, capsResult, demoResult] = await Promise.allSettled([
        loadEngine(),
        getCapabilities(),
        getDemo(),
      ]);
      if (cancelled) return;

      if (engineResult.status === "rejected") {
        setEngine({ status: "error", message: errorMessage(engineResult.reason) });
      } else {
        setEngine({ status: "ready" });
      }

      if (capsResult.status === "fulfilled" && capsResult.value.ok) {
        setCaps(capsResult.value.value);
      } else {
        setBootError("The server's capabilities could not be loaded.");
      }

      if (demoResult.status === "fulfilled" && demoResult.value.ok) {
        demoRef.current = demoResult.value.value;
        if (engineResult.status === "fulfilled") loadDemo(demoResult.value.value);
      } else {
        setSourceError("The demo could not be loaded. You can still upload a CSV.");
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [loadDemo]);

  const onLoadDemo = useCallback(async () => {
    if (engine.status !== "ready") return;
    if (demoRef.current) {
      loadDemo(demoRef.current);
      return;
    }
    setBusy("demo");
    const result = await getDemo();
    setBusy(null);
    if (!result.ok) {
      setSourceError(result.error.message);
      return;
    }
    demoRef.current = result.value;
    loadDemo(result.value);
  }, [engine.status, loadDemo]);

  const onCsvFile = useCallback(
    async (file: File) => {
      if (engine.status !== "ready") return;
      // One file at a time: a second one would race the first to the review.
      if (busy === "csv" || busy === "demo") {
        setSourceError(STILL_LOADING);
        return;
      }
      if (fileKind(file) === "workbook") {
        setSourceError(workbookMessage(file.name));
        return;
      }
      const tooLarge = `${file.name} is larger than 5 MiB. Split the file and review it in parts.`;
      // UTF-16 takes up to twice the bytes of the same text in UTF-8, the size the limit counts.
      if (file.size > 2 * MAX_CSV_BYTES) {
        setSourceError(tooLarge);
        return;
      }
      setBusy("csv");
      let read: TextResult;
      try {
        read = await readCsvFile(file);
      } catch (err) {
        setBusy(null);
        setSourceError(`${file.name} could not be read: ${errorMessage(err)}`);
        return;
      }
      if (!read.ok) {
        setBusy(null);
        setSourceError(read.message);
        return;
      }
      const { text, encoding } = read;
      if (utf8Length(text) > MAX_CSV_BYTES) {
        setBusy(null);
        setSourceError(tooLarge);
        return;
      }
      const inspected = inspectCsv(text);
      if (!inspected.ok) {
        setBusy(null);
        setSourceError(`${file.name}: ${inspected.error.message}`);
        return;
      }
      if (inspected.value.headers.length < 3) {
        setBusy(null);
        setSourceError(`${file.name} needs at least three columns to bind SKU, cases and units per case.`);
        return;
      }
      const nextBindings = chooseBindings(inspected.value, recipe?.bindings ?? bindings);
      const { result, current } = await latestRecipe("csv", () =>
        compileInstructions(applied, nextBindings, inspected.value.headers),
      );
      if (!current) return;

      setSource({
        name: file.name,
        text,
        headers: inspected.value.headers,
        rows: inspected.value.rows,
        blankRows: inspected.value.blank_rows,
        delimiter: inspected.value.delimiter,
        encoding,
        kind: "upload",
      });
      setBindings(nextBindings);
      setSourceError(null);
      setExportError(null);
      dropAiPlan();
      resetReview();
      if (result.ok) {
        setRecipe(result.value);
        setBindingError(null);
        setInstructionError(null);
        announce(`Loaded ${file.name}: ${rowCount(inspected.value.rows)}. Check the column bindings.`);
      } else {
        setRecipe(null);
        setBindingError(result.error.message);
        announce(`Loaded ${file.name}: ${rowCount(inspected.value.rows)}. The column bindings need a fix before review.`);
      }
    },
    [engine.status, busy, recipe, bindings, applied, latestRecipe, resetReview, dropAiPlan, announce],
  );

  const onBindingChange = useCallback(
    async (field: Field, header: string) => {
      if (!source || !bindings) return;
      // Picking a column another field uses swaps the two fields' columns.
      const other = FIELDS.find((candidate) => candidate !== field && bindings[candidate] === header);
      const next: Bindings = { ...bindings, [field]: header };
      if (other) next[other] = bindings[field];
      setBindings(next);
      if (!distinct(next)) {
        cancelRecipeRequests();
        setBindingError("Choose a different column for each field.");
        return;
      }
      setBindingError(null);
      const { result, current } = await latestRecipe("bindings", () =>
        compileInstructions(applied, next, source.headers),
      );
      if (!current) return;
      if (!result.ok) {
        // The selects go back to the columns the review still uses.
        setBindings(recipe?.bindings ?? bindings);
        setBindingError(result.error.message);
        return;
      }
      setRecipe(result.value);
      resetReview();
      announce(
        other
          ? `${FIELD_LABELS[field]} now reads from “${header}”, and ${FIELD_LABELS[other]} from “${bindings[field]}”.`
          : `${FIELD_LABELS[field]} now reads from “${header}”.`,
      );
    },
    [source, bindings, recipe, applied, latestRecipe, cancelRecipeRequests, resetReview, announce],
  );

  /** Compiles instruction lines; errors go to the panel the lines came from. */
  const applyInstructionLines = useCallback(
    async (lines: string[], from: "instructions" | "ai") => {
      if (!bindings) return false;
      if (!distinct(bindings)) {
        setBindingError("Choose a different column for each field.");
        return false;
      }
      const { result, current } = await latestRecipe(from === "ai" ? "ai-apply" : "instructions", () =>
        compileInstructions(lines, bindings, source?.headers ?? null),
      );
      if (!current) return false;
      if (!result.ok) {
        if (from === "ai") {
          setAiError(result.error);
          announce("The plan was not applied.");
        } else {
          setInstructionError(result.error);
          announce("The instructions were not applied.");
        }
        return false;
      }
      setRecipe(result.value);
      setApplied(result.value.instructions);
      setDraft(result.value.instructions.join("\n"));
      setInstructionError(null);
      setAiError(null);
      announce(`Applied ${result.value.steps.length} recipe step${result.value.steps.length === 1 ? "" : "s"}.`);
      return true;
    },
    [bindings, source, latestRecipe, announce],
  );

  const onApplyInstructions = useCallback(() => {
    void applyInstructionLines(instructionLines(draft), "instructions");
  }, [applyInstructionLines, draft]);

  const onInsertExample = useCallback((example: string) => {
    setDraft((previous) => {
      const lines = previous.split(/\r?\n/).filter((line) => line.trim() !== "");
      return [...lines, example].join("\n");
    });
  }, []);

  // ---- recipe download / upload / edit ----

  const applyRecipeObject = useCallback(
    async (value: unknown, label: string) => {
      const { result, current } = await latestRecipe("recipe", () =>
        validateRecipe(value, source?.headers ?? null),
      );
      if (!current) return;
      if (!result.ok) {
        setRecipeError(result.error);
        announce("The recipe was not applied.");
        return;
      }
      // Edits belong to the columns the review read them from.
      const changedBindings = !sameBindings(result.value.bindings, recipe?.bindings ?? null);
      setRecipe(result.value);
      setBindings(result.value.bindings);
      setApplied(result.value.instructions);
      setDraft(result.value.instructions.join("\n"));
      setRecipeError(null);
      setInstructionError(null);
      setBindingError(null);
      if (changedBindings) resetReview();
      announce(`Recipe applied from ${label}.`);
    },
    [source, recipe, latestRecipe, resetReview, announce],
  );

  const onRecipeFile = useCallback(
    async (file: File) => {
      // A recipe is checked against the file's headers, so it waits for a file that is loading.
      if (busy === "csv" || busy === "demo" || busy === "recipe") {
        setRecipeError(localError(`${file.name} was not applied: wait until the file or recipe has loaded.`));
        return;
      }
      let read: TextResult;
      try {
        read = await readRecipeFile(file);
      } catch (err) {
        setRecipeError(localError(`${file.name} could not be read: ${errorMessage(err)}`));
        return;
      }
      if (!read.ok) {
        setRecipeError(localError(read.message, "invalid_json"));
        return;
      }
      let value: unknown;
      try {
        value = JSON.parse(read.text);
      } catch {
        setRecipeError(localError(`${file.name} is not valid JSON.`, "invalid_json"));
        return;
      }
      await applyRecipeObject(value, file.name);
    },
    [busy, applyRecipeObject],
  );

  const onApplyRecipeJson = useCallback(
    async (text: string) => {
      let value: unknown;
      try {
        value = JSON.parse(text);
      } catch (err) {
        setRecipeError(localError(`The recipe is not valid JSON: ${errorMessage(err)}`, "invalid_json"));
        return;
      }
      await applyRecipeObject(value, "the JSON editor");
    },
    [applyRecipeObject],
  );

  // ---- drag and drop anywhere on the page: a CSV loads like an upload, a .json applies as a recipe ----

  useEffect(() => {
    const enter = (event: DragEvent) => {
      if (!draggingFiles(event)) return;
      event.preventDefault();
      dragDepth.current += 1;
      setDropping(true);
    };
    const over = (event: DragEvent) => {
      if (!draggingFiles(event)) return;
      // Without this the browser would open the dropped file in place of the app.
      event.preventDefault();
      if (event.dataTransfer) event.dataTransfer.dropEffect = "copy";
    };
    const leave = (event: DragEvent) => {
      if (!draggingFiles(event)) return;
      dragDepth.current = Math.max(0, dragDepth.current - 1);
      if (dragDepth.current === 0) setDropping(false);
    };
    const drop = (event: DragEvent) => {
      if (!draggingFiles(event)) return;
      event.preventDefault();
      dragDepth.current = 0;
      setDropping(false);
      const files = Array.from(event.dataTransfer?.files ?? []);
      const [file] = files;
      if (!file) return;
      if (files.length > 1) {
        setSourceError(`Drop one file at a time: ${files.length} files were dropped, and none was loaded.`);
        return;
      }
      switch (fileKind(file)) {
        case "recipe":
          void onRecipeFile(file);
          return;
        case "csv":
          void onCsvFile(file);
          return;
        case "workbook":
          setSourceError(workbookMessage(file.name));
          return;
        case "other":
          setSourceError(otherFileMessage(file.name));
      }
    };
    window.addEventListener("dragenter", enter);
    window.addEventListener("dragover", over);
    window.addEventListener("dragleave", leave);
    window.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("dragenter", enter);
      window.removeEventListener("dragover", over);
      window.removeEventListener("dragleave", leave);
      window.removeEventListener("drop", drop);
    };
  }, [onCsvFile, onRecipeFile]);

  const onDownloadRecipe = useCallback(() => {
    if (!recipe) return;
    downloadText("first-good-file.recipe.json", formatRecipe(recipe), "application/json");
    announce("Recipe downloaded.");
  }, [recipe, announce]);

  // ---- AI preview (private installations only) ----

  const onAiPreview = useCallback(
    async (instruction: string) => {
      const seq = ++aiSeq.current;
      setAiPlanning(true);
      setAiError(null);
      setAiPreview(null);
      const result = await previewAiPlan(instruction, source?.headers ?? []);
      if (seq !== aiSeq.current) return;
      setAiPlanning(false);
      if (!result.ok) {
        setAiError(result.error);
        return;
      }
      setAiPreview(result.value);
    },
    [source],
  );

  const onAiApply = useCallback(async () => {
    if (!aiPreview) return;
    // The instruction bar changes only once the plan has compiled.
    const ok = await applyInstructionLines(aiPreview.instructions, "ai");
    if (ok) setAiPreview(null);
  }, [aiPreview, applyInstructionLines]);

  // ---- engine run and review spec ----

  const edits = useMemo(() => normalizeEdits(model.edits, baselineRef.current), [model.edits]);

  const outcome = useMemo(() => {
    if (engine.status !== "ready" || !source || !recipe) return null;
    return processCsv(source.text, recipe, edits);
  }, [engine.status, source, recipe, edits]);

  useEffect(() => {
    if (!outcome?.ok) return;
    const edited = new Set(outcome.value.edited);
    for (const row of outcome.value.rows) {
      if (!edited.has(row.row) && !baselineRef.current.has(row.row)) {
        baselineRef.current.set(row.row, { ...row.original });
      }
    }
  }, [outcome]);

  const specCheck = useMemo(() => {
    if (!outcome?.ok) return null;
    return validateReviewSpec(
      buildReviewSpec(outcome.value, {
        filename: source?.name ?? null,
        instructions: recipe?.instructions.length ?? 0,
        limits: model.limits,
        baseline: baselineRef.current,
      }),
    );
  }, [outcome, source, recipe, model.limits]);

  useEffect(() => {
    if (specCheck && !specCheck.ok) console.error("Review spec rejected:", specCheck.issues);
  }, [specCheck]);

  const onFlip = useCallback(
    (flip: FlipOutcome | null, row: number | null) => {
      if (!flip) {
        // The edited row now sits beyond the rows shown in its section.
        if (row !== null) announce(`Row ${row} updated. Use “Show more” to find it.`);
        return;
      }
      const moved = flip.from !== undefined && flip.to !== undefined && flip.from !== flip.to;
      announce(moved ? `Row ${flip.row} moved to ${flip.to}.` : `Row ${flip.row} updated, still ${flip.to ?? "listed"}.`);
      flip.element.focus({ preventScroll: true });
      const reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
      window.setTimeout(
        () => flip.element.scrollIntoView({ block: "nearest", behavior: reduced ? "auto" : "smooth" }),
        reduced ? 0 : 720,
      );
    },
    [announce],
  );

  const onExport = useCallback(
    (which: ExportKind) => {
      if (!source || !recipe) return;
      const result = exportCsv(source.text, recipe, edits, which);
      if (!result.ok) {
        setExportError(result.error.message);
        return;
      }
      setExportError(null);
      // rejected.csv is for people: a byte order mark makes Excel read it as
      // UTF-8. accepted.csv is the feed and stays byte for byte as the engine wrote it.
      const text = which === "rejected" ? `﻿${result.value.csv}` : result.value.csv;
      downloadText(result.value.filename, text, "text/csv;charset=utf-8");
      announce(`Exported ${result.value.filename}.`);
    },
    [source, recipe, edits, announce],
  );

  // ---- render ----

  const result = outcome?.ok ? outcome.value : null;
  const editedCount = countEditedRows(edits);
  // While a file loads, controls that would compile a recipe against the old headers wait.
  const loading = busy === "csv" || busy === "demo";

  let review: ReactNode;
  if (engine.status === "error") {
    review = (
      <ReviewPlaceholder title="The data engine could not be loaded.">
        <p className="muted mono">{engine.message}</p>
      </ReviewPlaceholder>
    );
  } else if (engine.status === "loading" || (!source && !sourceError)) {
    review = <ReviewPlaceholder title="Loading the engine and the demo…" />;
  } else if (!source) {
    review = (
      <ReviewPlaceholder title="No file loaded.">
        <p className="muted">Load the demo or upload a CSV to review it.</p>
      </ReviewPlaceholder>
    );
  } else if (!recipe) {
    review = (
      <ReviewPlaceholder title="No valid recipe for this file yet.">
        <p className="muted">Fix the column bindings or the instructions on the left.</p>
      </ReviewPlaceholder>
    );
  } else if (outcome && !outcome.ok) {
    review = (
      <ReviewPlaceholder title="The engine rejected this file or recipe.">
        <p className="muted">
          <code>{outcome.error.code}</code> {outcome.error.message}
        </p>
      </ReviewPlaceholder>
    );
  } else if (specCheck && !specCheck.ok) {
    review = (
      <ReviewPlaceholder title="The review layout failed validation and was not rendered.">
        <ul className="muted mono spec-issues">
          {specCheck.issues.slice(0, 8).map((issue) => (
            <li key={issue}>{issue}</li>
          ))}
        </ul>
      </ReviewPlaceholder>
    );
  } else if (specCheck?.ok) {
    review = (
      <ReviewPanel
        spec={specCheck.spec}
        generation={generation}
        handlers={actionHandlers}
        rootRef={reviewRootRef}
        pendingFlip={pendingFlip}
        onFlip={onFlip}
      />
    );
  } else {
    review = <ReviewPlaceholder title="Preparing the review…" />;
  }

  const engineChip =
    engine.status === "ready" ? (
      <span className="chip chip-ok">WASM engine ready</span>
    ) : engine.status === "loading" ? (
      <span className="chip">Loading engine…</span>
    ) : (
      <span className="chip chip-bad">Engine unavailable</span>
    );

  return (
    <div className="app">
      <a className="skip-link" href="#review">
        Skip to the review
      </a>
      {dropping ? (
        <div className="drop-overlay" aria-hidden="true">
          <p>
            Drop a CSV to review it, or a recipe <code>.json</code> to apply it.
          </p>
        </div>
      ) : null}
      <header className="topbar">
        <div className="brand">
          <LogoMark />
          <div>
            <h1>First Good File</h1>
            <p className="tagline">
              Turn a supplier stock spreadsheet into an accepted inventory feed, and explain every rejected row.
            </p>
          </div>
        </div>
        <div className="topbar-chips">
          {engineChip}
          {caps ? (
            <span className={`chip ${caps.ai ? "chip-accent" : ""}`}>
              {caps.ai ? "Grammar + AI plans" : "Deterministic grammar"}
            </span>
          ) : null}
        </div>
      </header>

      {bootError ? <p className="boot-error" role="alert">{bootError}</p> : null}

      <div className="layout">
        <aside className="sidebar" aria-label="File, columns, instructions, recipe and export">
          <SourcePanel
            source={source}
            busy={busy === "csv" || busy === "demo" || engine.status !== "ready"}
            error={sourceError}
            onLoadDemo={() => void onLoadDemo()}
            onCsvFile={(file) => void onCsvFile(file)}
          />
          <BindingPanel
            headers={source?.headers ?? []}
            bindings={bindings}
            disabled={!source || loading}
            error={bindingError}
            onChange={(field, header) => void onBindingChange(field, header)}
          />
          <InstructionPanel
            draft={draft}
            applied={applied}
            grammar={caps?.grammar ?? []}
            busy={busy === "instructions"}
            disabled={!bindings || loading}
            error={instructionError}
            onDraftChange={setDraft}
            onApply={onApplyInstructions}
            onInsertExample={onInsertExample}
          />
          {caps?.ai ? (
            <AiPanel
              disabled={!bindings || loading}
              busy={aiPlanning}
              applying={busy === "ai-apply"}
              preview={aiPreview}
              error={aiError}
              onPreview={(instruction) => void onAiPreview(instruction)}
              onApply={() => void onAiApply()}
              onDiscard={() => {
                setAiPreview(null);
                setAiError(null);
              }}
            />
          ) : null}
          <RecipePanel
            recipe={recipe}
            busy={busy === "recipe" || loading}
            error={recipeError}
            onDownload={onDownloadRecipe}
            onRecipeFile={(file) => void onRecipeFile(file)}
            onApplyJson={(text) => void onApplyRecipeJson(text)}
          />
          <ExportPanel
            accepted={result?.accepted ?? null}
            rejected={result?.rejected ?? null}
            disabled={!result}
            edited={editedCount}
            error={exportError}
            onExport={onExport}
          />
        </aside>

        <main className="main" id="review" tabIndex={-1} aria-labelledby="review-title">
          <div className="main-header">
            <h2 id="review-title">Review</h2>
            <p className="status" role="status" aria-live="polite">
              {notice}
            </p>
          </div>
          {review}
        </main>
      </div>

      <footer className="footer">
        <span>
          Files stay in your browser. The server only sees instructions, header names and recipes.
        </span>
        <span className="mono">{caps?.recipe_version ?? "first-good-file.recipe.v1"}</span>
      </footer>
    </div>
  );
}

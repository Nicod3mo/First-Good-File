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
import { downloadText, readFileText } from "./download";
import {
  errorMessage,
  exportCsv,
  inspectCsv,
  loadEngine,
  processCsv,
  type ExportKind,
  type InspectResult,
} from "./engine/engine";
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
type Busy = null | "demo" | "csv" | "instructions" | "bindings" | "recipe" | "ai";

const distinct = (bindings: Bindings) =>
  new Set([bindings.sku, bindings.cases, bindings.units_per_case]).size === 3;

const sameBindings = (a: Bindings | null, b: Bindings | null) =>
  !!a && !!b && FIELDS.every((field) => a[field] === b[field]);

/** Keeps the current bindings when the new file has those headers; else uses suggestions. */
function chooseBindings(inspected: InspectResult, preferred: Bindings | null): Bindings {
  const { headers } = inspected;
  if (preferred && distinct(preferred) && FIELDS.every((field) => headers.includes(preferred[field]))) {
    return preferred;
  }
  const used = new Set<string>();
  const chosen: Partial<Bindings> = {};
  for (const field of FIELDS) {
    const suggestion = inspected.suggested?.[field];
    if (suggestion && headers.includes(suggestion) && !used.has(suggestion)) {
      chosen[field] = suggestion;
      used.add(suggestion);
    }
  }
  for (const field of FIELDS) {
    if (chosen[field] === undefined) {
      const free = headers.find((header) => !used.has(header)) ?? headers[0] ?? "";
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
  const [aiError, setAiError] = useState<ApiError | null>(null);
  const [notice, setNotice] = useState("");
  const [model, setModel] = useState<ReviewModel>(initialReviewModel);
  const [generation, setGeneration] = useState(0);

  const demoRef = useRef<Demo | null>(null);
  const recipeSeq = useRef(0);
  const baselineRef = useRef<Map<number, Cells>>(new Map());
  const modelRef = useRef(model);
  const reviewRootRef = useRef<HTMLDivElement | null>(null);
  const pendingFlip = useRef<PendingFlip | null>(null);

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
      setAiPreview(null);
      resetReview();
      announce(`Loaded the demo: ${inspected.value.rows} rows.`);
    },
    [announce, resetReview, cancelRecipeRequests],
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
      if (file.size > MAX_CSV_BYTES) {
        setSourceError(`${file.name} is larger than 5 MiB. Split the file and review it in parts.`);
        return;
      }
      setBusy("csv");
      let text: string;
      try {
        text = await readFileText(file);
      } catch (err) {
        setBusy(null);
        setSourceError(`${file.name} could not be read: ${errorMessage(err)}`);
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
        kind: "upload",
      });
      setBindings(nextBindings);
      setSourceError(null);
      setExportError(null);
      setAiPreview(null);
      resetReview();
      if (result.ok) {
        setRecipe(result.value);
        setBindingError(null);
        setInstructionError(null);
        announce(`Loaded ${file.name}: ${inspected.value.rows} rows. Check the column bindings.`);
      } else {
        setRecipe(null);
        setBindingError(result.error.message);
      }
    },
    [engine.status, recipe, bindings, applied, latestRecipe, resetReview, announce],
  );

  const onBindingChange = useCallback(
    async (field: Field, header: string) => {
      if (!source || !bindings) return;
      const next: Bindings = { ...bindings, [field]: header };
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
        setBindingError(result.error.message);
        return;
      }
      setRecipe(result.value);
      resetReview();
      announce(`${FIELD_LABELS[field]} now reads from “${header}”.`);
    },
    [source, bindings, applied, latestRecipe, cancelRecipeRequests, resetReview, announce],
  );

  const applyInstructionLines = useCallback(
    async (lines: string[]) => {
      if (!bindings) return false;
      if (!distinct(bindings)) {
        setBindingError("Choose a different column for each field.");
        return false;
      }
      const { result, current } = await latestRecipe("instructions", () =>
        compileInstructions(lines, bindings, source?.headers ?? null),
      );
      if (!current) return false;
      if (!result.ok) {
        setInstructionError(result.error);
        announce("The instructions were not applied.");
        return false;
      }
      setRecipe(result.value);
      setApplied(result.value.instructions);
      setDraft(result.value.instructions.join("\n"));
      setInstructionError(null);
      announce(`Applied ${result.value.steps.length} recipe step${result.value.steps.length === 1 ? "" : "s"}.`);
      return true;
    },
    [bindings, source, latestRecipe, announce],
  );

  const onApplyInstructions = useCallback(() => {
    void applyInstructionLines(instructionLines(draft));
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
      const changedBindings = !sameBindings(result.value.bindings, bindings);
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
    [source, bindings, latestRecipe, resetReview, announce],
  );

  const onRecipeFile = useCallback(
    async (file: File) => {
      let value: unknown;
      try {
        value = JSON.parse(await readFileText(file));
      } catch {
        setRecipeError(localError(`${file.name} is not valid JSON.`, "invalid_json"));
        return;
      }
      await applyRecipeObject(value, file.name);
    },
    [applyRecipeObject],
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

  const onDownloadRecipe = useCallback(() => {
    if (!recipe) return;
    downloadText("first-good-file.recipe.json", formatRecipe(recipe), "application/json");
    announce("Recipe downloaded.");
  }, [recipe, announce]);

  // ---- AI preview (private installations only) ----

  const onAiPreview = useCallback(
    async (instruction: string) => {
      setBusy("ai");
      setAiError(null);
      setAiPreview(null);
      const result = await previewAiPlan(instruction, source?.headers ?? []);
      setBusy(null);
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
    setDraft(aiPreview.instructions.join("\n"));
    const ok = await applyInstructionLines(aiPreview.instructions);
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
      downloadText(result.value.filename, result.value.csv, "text/csv;charset=utf-8");
      announce(`Exported ${result.value.filename}.`);
    },
    [source, recipe, edits, announce],
  );

  // ---- render ----

  const result = outcome?.ok ? outcome.value : null;
  const editedCount = countEditedRows(edits);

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
            disabled={!source}
            error={bindingError}
            onChange={(field, header) => void onBindingChange(field, header)}
          />
          <InstructionPanel
            draft={draft}
            applied={applied}
            grammar={caps?.grammar ?? []}
            busy={busy === "instructions"}
            disabled={!bindings}
            error={instructionError}
            onDraftChange={setDraft}
            onApply={onApplyInstructions}
            onInsertExample={onInsertExample}
          />
          {caps?.ai ? (
            <AiPanel
              disabled={!bindings}
              busy={busy === "ai"}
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
            busy={busy === "recipe"}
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

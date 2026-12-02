import { useEffect, useState, type ChangeEvent } from "react";
import type { ApiError, Recipe, Step } from "../types";
import { RECIPE_VERSION } from "../types";
import { DownloadIcon, UploadIcon } from "./icons";
import { Panel } from "./Panel";

interface RecipePanelProps {
  recipe: Recipe | null;
  busy: boolean;
  error: ApiError | null;
  onDownload: () => void;
  onRecipeFile: (file: File) => void;
  onApplyJson: (text: string) => void;
}

const text = (value: unknown) => (typeof value === "string" ? value : "");

export function describeStep(step: Step): string {
  switch (step.op) {
    case "strip_prefix":
      return `strip "${text(step.prefix)}" from ${text(step.field) || "sku"}`;
    case "multiply":
      return `${text(step.left) || "cases"} × ${text(step.right) || "units_per_case"} → ${text(step.into) || "units"}`;
    case "reject_duplicates":
      return `reject duplicate ${text(step.field) || "sku"}`;
    case "order":
      return `rejected rows ${text(step.rejected) || "first"}`;
    default:
      return step.op;
  }
}

export function formatRecipe(recipe: Recipe | null): string {
  return recipe ? `${JSON.stringify(recipe, null, 2)}\n` : "";
}

export function RecipePanel({
  recipe,
  busy,
  error,
  onDownload,
  onRecipeFile,
  onApplyJson,
}: RecipePanelProps) {
  const [json, setJson] = useState(() => formatRecipe(recipe));

  useEffect(() => {
    setJson(formatRecipe(recipe));
  }, [recipe]);

  const onChange = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file) onRecipeFile(file);
  };

  const edited = json !== formatRecipe(recipe);

  return (
    <Panel
      id="panel-recipe"
      step="4"
      title="Recipe"
      description={
        <>
          <code>{RECIPE_VERSION}</code> — download it, edit it, reapply it to next week&rsquo;s file.
        </>
      }
    >
      {recipe ? (
        <ol className="steps" aria-label="Recipe steps">
          {recipe.steps.map((step, index) => (
            <li key={`${index}:${step.op}`}>
              <span className="step-op">{step.op}</span>
              <span className="step-desc">{describeStep(step)}</span>
            </li>
          ))}
        </ol>
      ) : (
        <p className="muted">No recipe yet.</p>
      )}
      <div className="button-row">
        <button
          type="button"
          id="download-recipe"
          className="btn btn-secondary"
          onClick={onDownload}
          disabled={!recipe}
        >
          <DownloadIcon />
          Download recipe
        </button>
        <span className="file-button">
          <input
            id="recipe-file"
            className="file-input"
            type="file"
            accept=".json,application/json"
            onChange={onChange}
            disabled={busy}
          />
          <label htmlFor="recipe-file" className="btn btn-secondary" aria-disabled={busy}>
            <UploadIcon />
            Upload recipe
          </label>
        </span>
      </div>
      <details className="recipe-json">
        <summary>View or edit JSON</summary>
        <label htmlFor="recipe-json" className="sr-only">
          Recipe JSON
        </label>
        <textarea
          id="recipe-json"
          rows={14}
          value={json}
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          onChange={(event) => setJson(event.target.value)}
        />
        <div className="button-row">
          <button
            type="button"
            id="apply-recipe-json"
            className="btn btn-primary btn-sm"
            onClick={() => onApplyJson(json)}
            disabled={busy || json.trim() === ""}
          >
            Validate and apply
          </button>
          <button
            type="button"
            className="btn btn-ghost btn-sm"
            onClick={() => setJson(formatRecipe(recipe))}
            disabled={!edited}
          >
            Revert
          </button>
        </div>
      </details>
      {error ? (
        <div id="recipe-error" className="callout callout-error" role="alert">
          <p className="callout-title">{error.message}</p>
          {error.code ? <p className="callout-line mono">{error.code}</p> : null}
        </div>
      ) : null}
    </Panel>
  );
}

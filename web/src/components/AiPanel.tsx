import { useState } from "react";
import type { AiPreview, ApiError } from "../types";
import { describeStep } from "./RecipePanel";
import { SparkIcon } from "./icons";
import { Panel } from "./Panel";

interface AiPanelProps {
  disabled: boolean;
  /** A plan is being requested. */
  busy: boolean;
  /** The previewed plan is being compiled into the recipe. */
  applying: boolean;
  preview: AiPreview | null;
  error: ApiError | null;
  onPreview: (instruction: string) => void;
  onApply: () => void;
  onDiscard: () => void;
}

/**
 * Free-form instruction box, rendered only when the server reports
 * `capabilities.ai` (a private installation with a model configured).
 */
export function AiPanel({ disabled, busy, applying, preview, error, onPreview, onApply, onDiscard }: AiPanelProps) {
  const [instruction, setInstruction] = useState("");
  const canPreview = !disabled && !busy && !applying && instruction.trim().length > 0;

  return (
    <Panel
      id="panel-ai"
      step="3b"
      title="Describe it instead"
      badge={<span className="tag tag-private">private install</span>}
      description="Only this sentence, the column names and the allowed operations are sent to the configured model. Rows never leave the browser."
    >
      <form
        className="ai-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (canPreview) onPreview(instruction.trim());
        }}
      >
        <label htmlFor="ai-instruction" className="sr-only">
          Free-form instruction
        </label>
        <textarea
          id="ai-instruction"
          rows={3}
          maxLength={1000}
          placeholder="e.g. drop the SKU- prefix, compute units and flag repeated items"
          value={instruction}
          onChange={(event) => setInstruction(event.target.value)}
        />
        <button type="submit" id="ai-preview" className="btn btn-secondary" disabled={!canPreview}>
          <SparkIcon />
          {busy ? "Planning…" : "Preview plan"}
        </button>
      </form>

      {preview ? (
        <div className="ai-preview" id="ai-plan" aria-live="polite">
          <p className="callout-sub">Proposed instructions (validated by the server, not applied yet):</p>
          <ol className="ai-lines">
            {preview.instructions.map((line, index) => (
              <li key={`${index}:${line}`}>
                <code>{line}</code>
              </li>
            ))}
          </ol>
          <ol className="steps" aria-label="Proposed steps">
            {preview.steps.map((step, index) => (
              <li key={`${index}:${step.op}`}>
                <span className="step-op">{step.op}</span>
                <span className="step-desc">{describeStep(step)}</span>
              </li>
            ))}
          </ol>
          <div className="button-row">
            <button
              type="button"
              id="ai-apply"
              className="btn btn-primary"
              onClick={onApply}
              disabled={disabled || busy || applying}
            >
              {applying ? "Applying…" : "Apply plan"}
            </button>
            <button
              type="button"
              id="ai-discard"
              className="btn btn-ghost"
              onClick={onDiscard}
              disabled={applying}
            >
              Discard
            </button>
          </div>
        </div>
      ) : null}

      {error ? (
        <div id="ai-error" className="callout callout-error" role="alert">
          <p className="callout-title">{error.message}</p>
        </div>
      ) : null}
    </Panel>
  );
}

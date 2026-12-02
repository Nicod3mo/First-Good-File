import type { KeyboardEvent } from "react";
import type { ApiError, GrammarEntry } from "../types";
import { AlertIcon, CheckIcon } from "./icons";
import { Panel } from "./Panel";

interface InstructionPanelProps {
  draft: string;
  applied: string[];
  grammar: GrammarEntry[];
  busy: boolean;
  disabled: boolean;
  error: ApiError | null;
  onDraftChange: (value: string) => void;
  onApply: () => void;
  onInsertExample: (example: string) => void;
}

function SupportedList({
  entries,
  onInsertExample,
  compact = false,
}: {
  entries: GrammarEntry[];
  onInsertExample: (example: string) => void;
  compact?: boolean;
}) {
  return (
    <ul className="supported">
      {entries.map((entry) => (
        <li key={entry.form}>
          <code className="supported-form">{entry.form}</code>
          {entry.example ? (
            <button
              type="button"
              className="example"
              onClick={() => onInsertExample(entry.example)}
              title="Add this example to the instruction bar"
            >
              e.g. {entry.example}
            </button>
          ) : null}
          {entry.description && !compact ? <span className="supported-desc">{entry.description}</span> : null}
        </li>
      ))}
    </ul>
  );
}

export function InstructionPanel({
  draft,
  applied,
  grammar,
  busy,
  disabled,
  error,
  onDraftChange,
  onApply,
  onInsertExample,
}: InstructionPanelProps) {
  const dirty = draft.trim() !== applied.join("\n").trim();
  // The list helps with a line the grammar refused, not with a binding,
  // header or network problem.
  const aboutInstructions = error?.code === "unknown_instruction" || error?.code === "invalid_instruction";
  const supported = !aboutInstructions
    ? []
    : error?.supported && error.supported.length > 0
      ? error.supported
      : grammar;
  // The server's message already lists the supported forms; show them as a list instead.
  const unknown =
    error?.code === "unknown_instruction" && error.line !== undefined && error.instruction !== undefined;
  let title = error?.message ?? "";
  if (error && unknown) {
    title = `Line ${error.line}: “${error.instruction}” is not a supported instruction.`;
  } else if (error?.line !== undefined && !/\bline\s+\d+/i.test(error.message)) {
    title = `Line ${error.line}: ${error.message}`;
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      if (!disabled && !busy) onApply();
    }
  };

  return (
    <Panel
      id="panel-instructions"
      step="3"
      title="Instructions"
      description="One instruction per line. Applying turns them into a validated recipe."
    >
      <label htmlFor="instructions" className="sr-only">
        Instructions, one per line
      </label>
      <textarea
        id="instructions"
        className="instructions"
        rows={5}
        value={draft}
        spellCheck={false}
        autoCapitalize="off"
        autoComplete="off"
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? "instruction-error instructions-help" : "instructions-help"}
        onChange={(event) => onDraftChange(event.target.value)}
        onKeyDown={onKeyDown}
      />
      <div className="instruction-actions">
        <button
          type="button"
          id="apply-instructions"
          className="btn btn-primary"
          onClick={onApply}
          disabled={disabled || busy}
        >
          <CheckIcon />
          {busy ? "Applying…" : "Apply"}
        </button>
        <span id="instructions-help" className="hint">
          {dirty ? "Unapplied changes · " : ""}Ctrl+Enter applies
        </span>
      </div>

      {error ? (
        <div id="instruction-error" className="callout callout-error" role="alert">
          <p className="callout-title">
            <AlertIcon />
            {title}
          </p>
          {error.instruction !== undefined && !unknown ? (
            <p className="callout-line">
              You wrote <code>{error.instruction}</code>
            </p>
          ) : null}
          {supported.length > 0 ? (
            <>
              <p className="callout-sub">
                Supported instructions (case, extra spaces and a final period do not matter):
              </p>
              <SupportedList entries={supported} onInsertExample={onInsertExample} compact />
            </>
          ) : null}
        </div>
      ) : null}

      {!error && grammar.length > 0 ? (
        <details className="supported-forms">
          <summary>Supported instructions</summary>
          <SupportedList entries={grammar} onInsertExample={onInsertExample} />
        </details>
      ) : null}
    </Panel>
  );
}

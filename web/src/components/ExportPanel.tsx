import type { ExportKind } from "../engine/engine";
import { DownloadIcon } from "./icons";
import { Callout, Panel } from "./Panel";

interface ExportPanelProps {
  accepted: number | null;
  rejected: number | null;
  disabled: boolean;
  edited: number;
  error: string | null;
  onExport: (which: ExportKind) => void;
}

export function ExportPanel({ accepted, rejected, disabled, edited, error, onExport }: ExportPanelProps) {
  return (
    <Panel
      id="panel-export"
      step="5"
      title="Export"
      description={
        edited > 0
          ? `Generated in the browser and includes ${edited} edited row${edited === 1 ? "" : "s"}.`
          : "Generated in the browser from the current recipe."
      }
    >
      <div className="button-row">
        <button
          type="button"
          id="export-accepted"
          className="btn btn-secondary btn-export is-accepted"
          onClick={() => onExport("accepted")}
          disabled={disabled}
        >
          <DownloadIcon />
          accepted.csv
          {accepted !== null ? <span className="count-pill">{accepted}</span> : null}
        </button>
        <button
          type="button"
          id="export-rejected"
          className="btn btn-secondary btn-export is-rejected"
          onClick={() => onExport("rejected")}
          disabled={disabled}
        >
          <DownloadIcon />
          rejected.csv
          {rejected !== null ? <span className="count-pill">{rejected}</span> : null}
        </button>
      </div>
      <p className="hint">
        Accepted: <code>sku,cases,units_per_case,units</code> (normalized, exactly as the feed takes it).
        Rejected: <code>row,sku,cases,units_per_case,reason</code> (original text, marked as UTF-8 so Excel keeps
        accents).
      </p>
      {error ? <Callout id="export-error" title={error} /> : null}
    </Panel>
  );
}

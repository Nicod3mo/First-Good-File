import type { ChangeEvent } from "react";
import { FileIcon, PlayIcon, UploadIcon } from "./icons";
import { Callout, Panel } from "./Panel";

export interface LoadedSource {
  name: string;
  text: string;
  headers: string[];
  rows: number;
  kind: "demo" | "upload";
}

interface SourcePanelProps {
  source: LoadedSource | null;
  busy: boolean;
  error: string | null;
  onLoadDemo: () => void;
  onCsvFile: (file: File) => void;
}

const integer = new Intl.NumberFormat("en-US");

export function SourcePanel({ source, busy, error, onLoadDemo, onCsvFile }: SourcePanelProps) {
  const onChange = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file) onCsvFile(file);
  };

  return (
    <Panel
      id="panel-source"
      step="1"
      title="Stock file"
      description="Parsed by the WASM engine in this tab. The file is never uploaded."
    >
      <div className="button-row">
        <button type="button" className="btn btn-primary" onClick={onLoadDemo} disabled={busy}>
          <PlayIcon />
          Load demo
        </button>
        <span className="file-button">
          <input
            id="csv-file"
            className="file-input"
            type="file"
            accept=".csv,text/csv"
            onChange={onChange}
            disabled={busy}
          />
          <label htmlFor="csv-file" className="btn btn-secondary" aria-disabled={busy}>
            <UploadIcon />
            Upload CSV
          </label>
        </span>
      </div>
      {source ? (
        <p className="file-meta" id="source-meta">
          <FileIcon />
          <span className="mono file-name">{source.name}</span>
          <span>
            {integer.format(source.rows)} row{source.rows === 1 ? "" : "s"} · {source.headers.length} column
            {source.headers.length === 1 ? "" : "s"}
          </span>
          {source.kind === "demo" ? <span className="tag">demo</span> : null}
        </p>
      ) : null}
      {error ? <Callout id="source-error" title={error} /> : null}
    </Panel>
  );
}

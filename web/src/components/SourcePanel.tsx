import type { ChangeEvent } from "react";
import type { Encoding } from "../files";
import { FileIcon, PlayIcon, UploadIcon } from "./icons";
import { Callout, Panel } from "./Panel";

export interface LoadedSource {
  name: string;
  text: string;
  headers: string[];
  rows: number;
  /** Rows skipped because every cell was blank. */
  blankRows: number;
  /** The cell separator the engine found: ",", ";" or a tab. */
  delimiter: string;
  /** How the file's bytes were decoded. */
  encoding: Encoding;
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

const SEPARATORS: Record<string, string> = { ";": "semicolon-separated", "\t": "tab-separated" };

export function SourcePanel({ source, busy, error, onLoadDemo, onCsvFile }: SourcePanelProps) {
  const onChange = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (file) onCsvFile(file);
  };

  const details = source
    ? [
        `${integer.format(source.rows)} row${source.rows === 1 ? "" : "s"}`,
        `${source.headers.length} column${source.headers.length === 1 ? "" : "s"}`,
        SEPARATORS[source.delimiter],
        source.encoding === "UTF-8" ? undefined : source.encoding,
        source.blankRows > 0
          ? `${integer.format(source.blankRows)} blank row${source.blankRows === 1 ? "" : "s"} skipped`
          : undefined,
      ].filter((part): part is string => part !== undefined)
    : [];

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
            accept=".csv,.tsv,.txt,text/csv,text/tab-separated-values,text/plain"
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
          <span>{details.join(" · ")}</span>
          {source.kind === "demo" ? <span className="tag">demo</span> : null}
        </p>
      ) : null}
      {source?.encoding === "Windows-1252" ? (
        <Callout
          id="source-encoding"
          tone="info"
          title="This file is not UTF-8, so it was read as Windows-1252 (Western European)."
        >
          <p className="callout-sub">
            If accented letters or symbols look wrong, save the sheet as “CSV UTF-8” and load it again.
          </p>
        </Callout>
      ) : null}
      {error ? <Callout id="source-error" title={error} /> : null}
    </Panel>
  );
}

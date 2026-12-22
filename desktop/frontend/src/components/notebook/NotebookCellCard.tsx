import { useMemo } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { NotebookCell, NotebookCellStatus, NotebookOutputExtension } from "../../types";
import { DesktopSelect } from "../primitives/Select";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { NotebookOutputView } from "./NotebookOutputView";

type Props = {
  cell: NotebookCell;
  index: number;
  total: number;
  labels: AppCopy;
  /** Core reports this cell as running right now. */
  active: boolean;
  /** The unsaved text of this cell, when the user edited it. */
  draft?: string;
  languages: string[];
  defaultLanguage: string;
  /** A write or a kernel mutation is in flight: the controls that would race it are disabled. */
  busy: boolean;
  kernelBusy: boolean;
  running: boolean;
  artifactUrls: Record<string, string>;
  /** Artifact reads that failed for good, keyed by artifact id. */
  artifactErrors: Record<string, string>;
  onDraft: (cellId: string, value: string) => void;
  onSave: (cellId: string, source: string) => void;
  onRun: (cellId: string) => void;
  onDelete: (cellId: string) => void;
  onMove: (cellId: string, index: number) => void;
  onLanguage: (cell: NotebookCell, language: string) => void;
  onLoadArtifact: (reference: NotebookOutputExtension) => void;
  onRetryArtifact: (reference: NotebookOutputExtension) => void;
};

/** One notebook cell: its source editor, its last execution and its outputs. */
export function NotebookCellCard({
  cell, index, total, labels, active, draft, languages, defaultLanguage, busy, kernelBusy, running,
  artifactUrls, artifactErrors, onDraft, onSave, onRun, onDelete, onMove, onLanguage,
  onLoadArtifact, onRetryArtifact,
}: Props) {
  const source = draft ?? cell.source ?? "";
  const dirty = draft !== undefined && draft !== (cell.source ?? "");
  const language = cell.metadata?.lc?.language || defaultLanguage;
  const status: NotebookCellStatus = active ? "running" : cell.metadata?.lc?.status ?? "idle";
  const outputs = cell.outputs ?? [];
  const lines = useMemo(() => source.split("\n").length, [source]);
  const rows = Math.min(Math.max(lines + 1, 3), 24);
  const isCode = cell.cell_type === "code";

  return (
    <section className={`nb-cell ${isCode ? "is-code" : "is-text"} is-${status}`} aria-label={`${labels.notebookCell} ${index + 1}`}>
      <header className="nb-cell-head">
        {/* The position, for every cell; a code cell's execution order is its own "[n]" below. */}
        <span className="nb-cell-index" title={fill(labels.notebookCellCount, { count: index + 1 })}>
          {index + 1}
        </span>
        <span className="nb-cell-kind">{kindLabel(cell.cell_type, labels)}</span>
        {isCode && languages.length > 0 && (
          <DesktopSelect
            ariaLabel={labels.notebookCellLanguage}
            className="nb-cell-language"
            value={language}
            placeholder={labels.notebookCellLanguage}
            options={languages.map((value) => ({ value, label: value }))}
            onChange={(value) => onLanguage(cell, value)}
            disabled={busy || running}
            showDescriptionInTrigger={false}
            popoverPlacement="bottom"
          />
        )}
        <span
          className={`nb-cell-status is-${status}`}
          title={status === "cancelled" ? labels.notebookCellCancelledHint : undefined}
        >
          {statusLabel(status, labels)}
        </span>
        {isCode && cell.execution_count ? (
          <span className="nb-cell-meta" title={fill(labels.notebookCellExecution, { count: cell.execution_count })}>
            [{cell.execution_count}]
          </span>
        ) : null}
        {cell.metadata?.lc?.durationMs ? (
          <span className="nb-cell-meta">{fill(labels.notebookCellDuration, { ms: cell.metadata.lc.durationMs })}</span>
        ) : null}
        {cell.metadata?.lc?.exitCode !== undefined && cell.metadata.lc.exitCode !== 0 ? (
          <span className="nb-cell-meta is-error">exit {cell.metadata.lc.exitCode}</span>
        ) : null}
        {cell.metadata?.lc?.stateStatus === "lost" && (
          <span className="nb-cell-meta is-error" title={labels.notebookKernelLost}>
            {labels.notebookKernelLostShort}
          </span>
        )}
        {cell.metadata?.lc?.partialEffects && (
          <span className="nb-cell-meta is-error">{labels.notebookPartialEffects}</span>
        )}
        {dirty && <span className="nb-cell-dirty">{labels.notebookCellDirty}</span>}
        <div className="nb-cell-actions">
          {isCode && (
            <IconButton
              icon={<Icon name="run" size={14} />}
              label={labels.notebookCellRunHint}
              onClick={() => onRun(cell.id)}
              // A save in flight must not swallow the click: the run waits for it and executes the
              // text the user sees. A reset or close in flight disables the control, and the keyboard
              // shortcut — which reaches the run even when the button is disabled — waits for the same
              // kernel mutation in the page's hook.
              disabled={kernelBusy || running}
            />
          )}
          <IconButton
            icon={<Icon name="moveUp" size={14} />}
            label={labels.notebookCellMoveUp}
            onClick={() => onMove(cell.id, index - 1)}
            disabled={busy || running || index === 0}
          />
          <IconButton
            icon={<Icon name="moveDown" size={14} />}
            label={labels.notebookCellMoveDown}
            onClick={() => onMove(cell.id, index + 1)}
            disabled={busy || running || index === total - 1}
          />
          <IconButton
            icon={<Icon name="delete" size={14} />}
            label={labels.notebookCellDelete}
            onClick={() => onDelete(cell.id)}
            disabled={busy || running}
          />
        </div>
      </header>
      <textarea
        className="nb-cell-source"
        aria-label={isCode ? labels.notebookCellPlaceholder : labels.notebookCellMarkdownPlaceholder}
        placeholder={isCode ? labels.notebookCellPlaceholder : labels.notebookCellMarkdownPlaceholder}
        spellCheck={false}
        rows={rows}
        value={source}
        onChange={(event) => onDraft(cell.id, event.target.value)}
        onBlur={() => onSave(cell.id, source)}
        onKeyDown={(event) => {
          if ((event.metaKey || event.ctrlKey) && event.key === "Enter" && isCode) {
            event.preventDefault();
            onRun(cell.id);
          }
        }}
      />
      {isCode && outputs.length > 0 && (
        <div className="nb-cell-outputs">
          {outputs.map((output, outputIndex) => (
            <NotebookOutputView
              key={`${cell.id}-${outputIndex}`}
              output={output}
              labels={labels}
              artifactUrls={artifactUrls}
              artifactErrors={artifactErrors}
              onLoadArtifact={onLoadArtifact}
              onRetryArtifact={onRetryArtifact}
            />
          ))}
        </div>
      )}
      {isCode && outputs.length === 0 && status === "ok" && (
        <div className="nb-cell-empty">{labels.notebookCellNoOutput}</div>
      )}
      {cell.metadata?.lc?.truncated && (
        <div className="nb-cell-truncated">{labels.notebookCellOutputsDropped}</div>
      )}
    </section>
  );
}

function kindLabel(kind: NotebookCell["cell_type"], labels: AppCopy): string {
  if (kind === "markdown") return labels.notebookCellMarkdown;
  if (kind === "raw") return labels.notebookCellRaw;
  return labels.notebookCellCode;
}

function statusLabel(status: NotebookCellStatus, labels: AppCopy): string {
  switch (status) {
    case "ok": return labels.notebookCellOK;
    case "error": return labels.notebookCellError;
    case "cancelled": return labels.notebookCellCancelled;
    case "skipped": return labels.notebookCellSkipped;
    case "running": return labels.notebookCellRunning;
    default: return labels.notebookCellPending;
  }
}

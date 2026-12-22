import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { KernelRow } from "./notebook-kernels";

type Props = {
  row: KernelRow;
  labels: AppCopy;
  /** A write, a kernel mutation or a run is in flight: the kernel actions would race it. */
  locked: boolean;
  /** The variables view shows this row's kernel. */
  variablesOpen: boolean;
  variablesId: string;
  onVariables: (row: KernelRow) => void;
  onRestart: (kernelId: string) => void;
  onReset: (language: string) => void;
  onClose: (language: string) => void;
};

/**
 * One language's kernel in the toolbar: its state and generation, and the actions on it. Variables only
 * reads what the kernel holds; Restart keeps the kernel workspace's files, Reset clears the language's
 * variables, Close stops the kernel.
 */
export function NotebookKernelRow({
  row, labels, locked, variablesOpen, variablesId, onVariables, onRestart, onReset, onClose,
}: Props) {
  const unavailable = locked || !row.alive;
  return (
    <span className={`nb-kernel ${row.alive ? "is-live" : "is-stopped"}`} role="group" aria-label={row.language}>
      <span className="nb-kernel-dot" aria-hidden />
      <span className="nb-kernel-name">{row.language}</span>
      <span className="nb-kernel-state">{row.state || labels.notebookKernelNone}</span>
      {row.generation > 0 && (
        <span className="nb-kernel-generation">
          {fill(labels.notebookKernelGeneration, { generation: row.generation })}
        </span>
      )}
      <span className="nb-kernel-actions">
        <button
          type="button"
          className={`nb-kernel-action ${variablesOpen ? "is-active" : ""}`}
          title={labels.notebookKernelVariablesHint}
          aria-expanded={variablesOpen}
          aria-controls={variablesOpen ? variablesId : undefined}
          onClick={() => onVariables(row)}
          // An open view can always be closed; a new read waits for the kernel to be idle.
          disabled={!variablesOpen && (unavailable || !row.kernelId)}
        >
          {labels.notebookKernelVariables}
        </button>
        <button
          type="button"
          className="nb-kernel-action"
          title={labels.notebookKernelRestartHint}
          onClick={() => onRestart(row.kernelId)}
          disabled={unavailable || !row.kernelId}
        >
          {labels.notebookKernelRestart}
        </button>
        <button
          type="button"
          className="nb-kernel-action"
          title={labels.notebookKernelResetHint}
          onClick={() => onReset(row.language)}
          disabled={unavailable}
        >
          {labels.notebookKernelReset}
        </button>
        <button
          type="button"
          className="nb-kernel-action"
          title={labels.notebookKernelCloseHint}
          onClick={() => onClose(row.language)}
          disabled={unavailable}
        >
          {labels.notebookKernelClose}
        </button>
      </span>
    </span>
  );
}

import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { KernelVariablesState } from "./useKernelVariables";

type Props = {
  id: string;
  state: KernelVariablesState;
  labels: AppCopy;
  /** A write, a kernel mutation or a run is in flight: a new read waits for it. */
  locked: boolean;
  onRefresh: () => void;
  onClose: () => void;
};

/**
 * The names and types one kernel holds, as Core reported them for the kernel and generation in the
 * header. Read-only: nothing here runs code or edits a value.
 */
export function NotebookKernelVariables({ id, state, labels, locked, onRefresh, onClose }: Props) {
  if (state.phase === "closed") return null;
  const { target } = state;
  const title = fill(labels.notebookKernelVariablesTitle, { language: target.language });
  const inspection = state.phase === "ready" ? state.inspection : null;

  return (
    <section id={id} className="nb-variables" aria-label={title} aria-busy={state.phase === "loading"}>
      <header className="nb-variables-head">
        <span className="nb-variables-title">{title}</span>
        <span className="nb-variables-meta">{fill(labels.notebookKernelGeneration, { generation: target.generation })}</span>
        <span className="nb-variables-actions">
          <IconButton
            size="sm"
            icon={<Icon name="refresh" size={13} />}
            label={labels.notebookKernelVariablesRefresh}
            onClick={onRefresh}
            disabled={locked || state.phase === "loading"}
          />
          <IconButton size="sm" icon={<Icon name="close" size={13} />} label={labels.notebookKernelVariablesClose} onClick={onClose} />
        </span>
      </header>
      {state.phase === "loading" && <p className="nb-variables-note" role="status">{labels.notebookKernelVariablesLoading}</p>}
      {state.phase === "error" && (
        <p className="nb-variables-error" role="alert">
          <strong>{labels.notebookKernelVariablesError}</strong>
          <span>{state.error}</span>
        </p>
      )}
      {inspection && inspection.entries.length === 0 && (
        <p className="nb-variables-note">{labels.notebookKernelVariablesEmpty}</p>
      )}
      {inspection && inspection.entries.length > 0 && (
        <>
          <table className="nb-variables-list">
            <thead>
              <tr>
                <th scope="col">{labels.notebookKernelVariableName}</th>
                <th scope="col">{labels.notebookKernelVariableType}</th>
              </tr>
            </thead>
            <tbody>
              {inspection.entries.map((entry) => (
                <tr key={`${entry.name}:${entry.type}`}>
                  <td className="nb-variables-name" title={entry.name}>{entry.name}</td>
                  <td className="nb-variables-type" title={entry.type}>{entry.type}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <p className="nb-variables-note">
            {fill(labels.notebookKernelVariablesCount, { shown: inspection.entries.length, total: inspection.total })}
          </p>
          {inspection.truncated && <p className="nb-variables-truncated">{labels.notebookKernelVariablesTruncated}</p>}
        </>
      )}
    </section>
  );
}

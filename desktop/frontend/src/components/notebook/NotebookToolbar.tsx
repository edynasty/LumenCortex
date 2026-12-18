import { useId, useMemo } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { ExecutionKernel, ExecutionNotebook, ExecutionNotebookInfo } from "../../types";
import { Button } from "../primitives/Button";
import { DesktopSelect } from "../primitives/Select";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { kernelRows } from "./notebook-kernels";
import { NotebookKernelRow } from "./NotebookKernelRow";
import { NotebookKernelVariables } from "./NotebookKernelVariables";
import { useKernelVariables } from "./useKernelVariables";

type Props = {
  sessionId: string;
  notebooks: ExecutionNotebookInfo[];
  notebook: ExecutionNotebook | null;
  kernels: ExecutionKernel[];
  languages: string[];
  labels: AppCopy;
  busy: string;
  running: boolean;
  onSelect: (ref: string) => void;
  onNew: () => void;
  onImport: () => void;
  onExport: () => void;
  onDelete: () => void;
  onRunAll: () => void;
  onReplay: () => void;
  onCancel: () => void;
  onRefresh: () => void;
  onRestartKernel: (kernelId: string) => void;
  onResetKernel: (language: string) => void;
  onCloseKernel: (language: string) => void;
};

/**
 * The notebook's header: which notebook is open, its saved version, the actions that run or
 * reproduce it, and the live kernel of each language it uses.
 */
export function NotebookToolbar({
  sessionId, notebooks, notebook, kernels, languages, labels, busy, running,
  onSelect, onNew, onImport, onExport, onDelete, onRunAll, onReplay, onCancel, onRefresh,
  onRestartKernel, onResetKernel, onCloseKernel,
}: Props) {
  const options = notebooks.map((entry) => ({
    value: entry.id,
    label: entry.withdrawn ? labels.notebookWithdrawn : entry.title || labels.notebookUntitled,
    description: fill(labels.notebookVersion, { version: entry.version }),
  }));
  const languageKernels = useMemo(() => kernelRows(notebook, kernels, languages), [kernels, languages, notebook]);
  const variables = useKernelVariables(sessionId, languageKernels);
  const variablesId = useId();
  const locked = busy !== "" || running;

  return (
    <div className="nb-toolbar">
      <div className="nb-toolbar-row">
        <DesktopSelect
          ariaLabel={labels.notebookSelect}
          className="nb-toolbar-select"
          value={notebook?.id ?? ""}
          placeholder={labels.notebookSelect}
          options={options}
          onChange={onSelect}
          disabled={busy !== "" || running || options.length === 0}
          showDescriptionInTrigger={false}
          popoverPlacement="bottom"
        />
        {notebook && (
          <span className="nb-toolbar-version">
            {fill(labels.notebookVersion, { version: notebook.version })}
          </span>
        )}
        <div className="nb-toolbar-actions">
          <Button size="sm" variant="ghost" icon={<Icon name="plus" size={14} />} onClick={onNew} disabled={busy !== "" || running}>
            <span className="nb-label">{labels.notebookNew}</span>
          </Button>
          <IconButton icon={<Icon name="import" size={15} />} label={labels.notebookImport} onClick={onImport} disabled={busy !== "" || running} />
          <IconButton icon={<Icon name="copy" size={15} />} label={labels.notebookExport} onClick={onExport} disabled={!notebook || busy !== "" || running} />
          <IconButton icon={<Icon name="refresh" size={15} />} label={labels.notebookRefresh} onClick={onRefresh} disabled={busy !== ""} />
          <IconButton icon={<Icon name="delete" size={15} />} label={labels.notebookDelete} onClick={onDelete} disabled={!notebook || busy !== "" || running} />
        </div>
        <div className="nb-toolbar-run">
          {running ? (
            <Button size="sm" variant="secondary" icon={<Icon name="stop" size={13} />} onClick={onCancel}>
              <span className="nb-label">{labels.notebookCancel}</span>
            </Button>
          ) : (
            <>
              <Button
                size="sm"
                variant="primary"
                icon={<Icon name="run" size={13} />}
                onClick={onRunAll}
                disabled={!notebook || busy !== "" || languages.length === 0}
                title={labels.notebookRunAllHint}
              >
                <span className="nb-label">{labels.notebookRunAll}</span>
              </Button>
              <Button
                size="sm"
                variant="secondary"
                icon={<Icon name="retry" size={13} />}
                onClick={onReplay}
                disabled={!notebook || busy !== "" || languages.length === 0}
                title={labels.notebookReplayHint}
              >
                <span className="nb-label">{labels.notebookReplay}</span>
              </Button>
            </>
          )}
        </div>
      </div>
      <div className="nb-kernels" role="group" aria-label={labels.notebookKernels}>
        {languageKernels.length === 0 && <span className="nb-kernel-empty">{labels.notebookKernelNone}</span>}
        {languageKernels.map((row) => (
          <NotebookKernelRow
            key={row.language}
            row={row}
            labels={labels}
            locked={locked}
            variablesOpen={variables.openLanguage === row.language}
            variablesId={variablesId}
            onVariables={variables.toggle}
            onRestart={onRestartKernel}
            onReset={onResetKernel}
            onClose={onCloseKernel}
          />
        ))}
      </div>
      <NotebookKernelVariables
        id={variablesId}
        state={variables.state}
        labels={labels}
        locked={locked}
        onRefresh={variables.refresh}
        onClose={variables.close}
      />
    </div>
  );
}

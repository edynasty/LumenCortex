import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ExecutionKernel, ExecutionNotebook, ExecutionNotebookInfo } from "../../types";
import { Button } from "../primitives/Button";
import { DesktopSelect } from "../primitives/Select";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";

type Props = {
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
  onResetKernel: (language: string) => void;
  onCloseKernel: (language: string) => void;
};

/**
 * The notebook's header: which notebook is open, its saved version, the actions that run or
 * reproduce it, and the live kernel of each language it uses.
 */
export function NotebookToolbar({
  notebooks, notebook, kernels, languages, labels, busy, running,
  onSelect, onNew, onImport, onExport, onDelete, onRunAll, onReplay, onCancel, onRefresh,
  onResetKernel, onCloseKernel,
}: Props) {
  const options = notebooks.map((entry) => ({
    value: entry.id,
    label: entry.withdrawn ? labels.notebookWithdrawn : entry.title || labels.notebookUntitled,
    description: labels.notebookVersion.replace("{version}", String(entry.version)),
  }));
  const languageKernels = kernelRows(notebook, kernels, languages);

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
            {labels.notebookVersion.replace("{version}", String(notebook.version))}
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
          <span
            key={row.language}
            className={`nb-kernel ${row.alive ? "is-live" : "is-stopped"}`}
            role="group"
            aria-label={row.language}
          >
            <span className="nb-kernel-dot" aria-hidden />
            <span className="nb-kernel-name">{row.language}</span>
            <span className="nb-kernel-state">{row.state || labels.notebookKernelNone}</span>
            {row.generation > 0 && (
              <span className="nb-kernel-generation">
                {labels.notebookKernelGeneration.replace("{generation}", String(row.generation))}
              </span>
            )}
            <span className="nb-kernel-actions">
              <button
                type="button"
                className="nb-kernel-action"
                title={labels.notebookKernelResetHint}
                onClick={() => onResetKernel(row.language)}
                disabled={busy !== "" || running || !row.alive}
              >
                {labels.notebookKernelReset}
              </button>
              <button
                type="button"
                className="nb-kernel-action"
                title={labels.notebookKernelCloseHint}
                onClick={() => onCloseKernel(row.language)}
                disabled={busy !== "" || running || !row.alive}
              >
                {labels.notebookKernelClose}
              </button>
            </span>
          </span>
        ))}
      </div>
    </div>
  );
}

type KernelRow = {
  language: string;
  state: string;
  generation: number;
  alive: boolean;
};

/**
 * One row per language the notebook uses (or a kernel exists for), with the kernel that is current: the
 * newest live one, and only when none is live the newest one by creation. Generation counts the
 * restarts of one kernel, so it never orders two kernels: picking the highest generation showed a
 * STOPPED kernel and sent Reset and Close to a kernel that was gone.
 */
function kernelRows(notebook: ExecutionNotebook | null, kernels: ExecutionKernel[], languages: string[]): KernelRow[] {
  const used = new Set<string>(languages);
  for (const cell of notebook?.document.cells ?? []) {
    if (cell.cell_type !== "code") continue;
    const language = cell.metadata?.lc?.language || notebook?.document.metadata?.lc?.defaultLanguage || "";
    if (language) used.add(language);
  }
  for (const kernel of kernels) if (kernel.language) used.add(kernel.language);
  const rows: KernelRow[] = [];
  for (const language of used) {
    const candidates = kernels.filter((kernel) => kernel.language === language);
    const newest = currentKernel(candidates);
    rows.push({
      language,
      state: newest?.state ?? "",
      generation: newest?.generation ?? 0,
      alive: newest?.alive ?? false,
    });
  }
  return rows.sort((left, right) => left.language.localeCompare(right.language));
}

/**
 * The current kernel of one language: the newest live one by creation, and only when no kernel is live
 * the newest one. Core lists kernels oldest first, so the last live entry is the one a run uses.
 */
function currentKernel(kernels: ExecutionKernel[]): ExecutionKernel | null {
  const live = kernels.filter((kernel) => kernel.alive);
  const candidates = live.length > 0 ? live : kernels;
  return candidates.reduce<ExecutionKernel | null>((best, kernel) => {
    if (!best) return kernel;
    if (best.createdAt && kernel.createdAt) {
      return kernel.createdAt >= best.createdAt ? kernel : best;
    }
    // A host that does not report creation time falls back to the list order Core sends (oldest first).
    return kernel;
  }, null);
}

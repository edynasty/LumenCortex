import { useEffect, useMemo, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { NotebookCell, RuntimeEvent } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import { LoadingState } from "../primitives/LoadingState";
import { DesktopSelect } from "../primitives/Select";
import { TextField } from "../primitives/TextField";
import { NotebookCellCard } from "./NotebookCellCard";
import { NotebookToolbar } from "./NotebookToolbar";
import { useExecutionNotebook } from "./useExecutionNotebook";
import { ResourceInspector } from "../inspector/ResourceInspector";
import "./notebook.css";

type Props = {
  sessionId: string;
  labels: AppCopy;
  /** Core's runtime events: a cell's start and finish refresh the page while a run is in flight. */
  events: RuntimeEvent[];
};

/**
 * The session's multi-language notebook. Core owns the document, its version and the kernels; this
 * page shows them, edits cells through the versioned cell API, and runs them on the language's
 * kernel. Opening a notebook, or importing one, never executes a cell.
 *
 * A different session is a different page: the key gives it fresh state, so a read still in flight
 * for the previous session - its document, kernels, runs, drafts or previews - lands on the page that
 * asked for it, which is gone, and never on this one.
 */
export function ExecutionNotebookWorkspace(props: Props) {
  return <SessionNotebookPage key={props.sessionId} {...props} />;
}

function SessionNotebookPage({ sessionId, labels, events }: Props) {
  const page = useExecutionNotebook(sessionId, labels);
  const {
    notebook, notebooks, kernels, languages, evalConfig, drafts, artifacts, artifactErrors,
    running, status, actions,
  } = page;
  const [creating, setCreating] = useState(false);
  const [title, setTitle] = useState("");
  const [createLanguage, setCreateLanguage] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [newKind, setNewKind] = useState<"code" | "markdown">("code");
  const [newLanguage, setNewLanguage] = useState("");

  const defaultLanguage = notebook?.document.metadata?.lc?.defaultLanguage || languages[0] || "";
  const cells = notebook?.document.cells ?? [];
  const codeLanguage = newLanguage || defaultLanguage;
  const configuredRuntime = [evalConfig?.python, evalConfig?.javascript, ...(evalConfig?.runtimes ?? []).map((runtime) => runtime.id)].filter(Boolean).join(" · ");
  // The cell Core last reported as running, so progress is visible before the cell finishes.
  const activeCell = useMemo(() => {
    for (let index = events.length - 1; index >= 0; index -= 1) {
      const event = events[index];
      if (event.type !== "execution_notebook.cell" || (event.sessionId && event.sessionId !== sessionId)) continue;
      const cellId = typeof event.data?.cellId === "string" ? event.data.cellId : "";
      return event.data?.status === "running" ? cellId : "";
    }
    return "";
  }, [events, sessionId]);

  // A run publishes execution_notebook events; refresh quietly so each finished cell appears while
  // the run's own call is still in flight.
  const refresh = useRef(actions.refresh);
  refresh.current = actions.refresh;
  const lastSeq = useRef(0);
  useEffect(() => {
    const newest = events.reduce((max, event) => Math.max(max, event.seq), lastSeq.current);
    const fresh = events.filter((event) => event.seq > lastSeq.current && (!event.sessionId || event.sessionId === sessionId));
    lastSeq.current = newest;
    if (!fresh.some((event) => event.type.startsWith("execution_notebook.") || event.type === "notebook.updated" || event.type === "notebook.deleted")) {
      return;
    }
    const timer = setTimeout(() => void refresh.current(true), 250);
    return () => clearTimeout(timer);
  }, [events, sessionId]);

  useEffect(() => {
    if (!creating) return;
    setTitle("");
    setCreateLanguage(defaultLanguage);
  }, [creating, defaultLanguage]);

  // The artifact actions are stable: a new function on every render would restart every output's load
  // effect, and a page that re-renders would ask Core for the same bytes again.
  const loadArtifact = actions.loadArtifact;
  const retryArtifact = actions.retryArtifact;

  const openCreate = () => setCreating(true);
  const create = async () => {
    const created = await actions.create(title.trim() || labels.notebookUntitled, createLanguage);
    if (created) setCreating(false);
  };
  const addCell = async () => {
    await actions.addCell(newKind, newKind === "code" ? codeLanguage : "");
  };

  return (
    <div className="notebook-view">
      <NotebookToolbar
        sessionId={sessionId}
        notebooks={notebooks}
        notebook={notebook}
        kernels={kernels}
        languages={languages}
        labels={labels}
        busy={status.busy}
        running={running}
        onSelect={(ref) => void actions.open(ref)}
        onNew={openCreate}
        onImport={() => void actions.importFile()}
        onExport={() => void actions.exportFile()}
        onDelete={() => setConfirmDelete(true)}
        onRunAll={() => void actions.runAll(false)}
        onReplay={() => void actions.runAll(true)}
        onCancel={() => void actions.cancel()}
        onRefresh={() => void actions.refresh()}
        onRestartKernel={(kernelId) => void actions.restartKernel(kernelId)}
        onResetKernel={(language) => void actions.controlKernel("reset", language)}
        onCloseKernel={(language) => void actions.controlKernel("close", language)}
      />

      {status.runtimesError && (
        <div className="nb-banner is-warning" role="status">
          <Icon name="interrupted" size={13} />
          <div>
            <strong>{labels.notebookRuntimesError}</strong>
            <span>{evalConfig?.enabled === false ? labels.notebookHostDisabled : status.runtimesError}</span>
          </div>
        </div>
      )}
      {!status.runtimesError && languages.length === 0 && (
        <div className="nb-banner is-warning">
          <Icon name="interrupted" size={13} />
          <div>
            <strong>{labels.notebookRuntimeMissing}</strong>
            <span>
              {labels.notebookRuntimeMissingHint}
              {configuredRuntime && ` (${configuredRuntime})`}
            </span>
          </div>
        </div>
      )}
      {status.kernelsError && (
        <div className="nb-banner is-warning" role="status">
          <Icon name="interrupted" size={13} />
          <div>
            <strong>{labels.notebookKernelsError}</strong>
            <span>{status.kernelsError}</span>
          </div>
        </div>
      )}
      {status.error && (
        <div className="nb-banner is-error" role="alert">
          <Icon name="failed" size={13} />
          <div>
            <strong>{labels.notebookErrorTitle}</strong>
            <span>{status.error}</span>
          </div>
          <button type="button" className="nb-banner-close" aria-label={labels.close} onClick={actions.clearNotice}>
            <Icon name="close" size={13} />
          </button>
        </div>
      )}
      {status.notice && (
        <div className="nb-banner is-notice">
          <Icon name="checkmark" size={13} />
          <span>{status.notice}</span>
          <button type="button" className="nb-banner-close" aria-label={labels.close} onClick={actions.clearNotice}>
            <Icon name="close" size={13} />
          </button>
        </div>
      )}

      <div className="nb-body">
        {status.loading && !notebook && <LoadingState label={labels.notebookLoading} />}
        {!status.loading && !notebook && (
          <EmptyState
            icon={<Icon name="notebook" size={22} />}
            title={labels.notebookEmptyTitle}
            body={labels.notebookEmpty}
            action={
              <div className="nb-empty-actions">
                <Button size="sm" variant="primary" icon={<Icon name="plus" size={13} />} onClick={openCreate}>
                  {labels.notebookNew}
                </Button>
                <Button size="sm" variant="secondary" icon={<Icon name="import" size={13} />} onClick={() => void actions.importFile()}>
                  {labels.notebookImport}
                </Button>
              </div>
            }
          />
        )}
        {notebook && cells.length === 0 && (
          <div className="nb-empty-cells">{labels.notebookEmptyCells}</div>
        )}
        {cells.map((cell: NotebookCell, index: number) => (
          <NotebookCellCard
            key={cell.id}
            cell={cell}
            index={index}
            total={cells.length}
            active={cell.id === activeCell}
            labels={labels}
            draft={drafts[cell.id]}
            languages={languages}
            defaultLanguage={defaultLanguage}
            busy={status.busy !== ""}
            kernelBusy={status.busy === "reset" || status.busy === "close" || status.busy === "restart"}
            running={running}
            artifactUrls={artifacts}
            artifactErrors={artifactErrors}
            onDraft={actions.setDraft}
            onSave={(cellId, source) => void actions.saveCell(cellId, source)}
            onRun={(cellId) => void actions.runCell(cellId)}
            onDelete={(cellId) => void actions.deleteCell(cellId)}
            onMove={(cellId, index) => void actions.moveCell(cellId, index)}
            onLanguage={(entry, language) => void actions.setCellLanguage(entry, language)}
            onLoadArtifact={loadArtifact}
            onRetryArtifact={retryArtifact}
          />
        ))}
        {notebook && (
          <div className="nb-add">
            <DesktopSelect
              ariaLabel={labels.notebookCellType}
              value={newKind}
              placeholder={labels.notebookCellAdd}
              options={[
                { value: "code", label: labels.notebookCellCode },
                { value: "markdown", label: labels.notebookCellMarkdown },
              ]}
              onChange={(value) => setNewKind(value === "markdown" ? "markdown" : "code")}
              showDescriptionInTrigger={false}
              popoverPlacement="top"
            />
            {newKind === "code" && languages.length > 0 && (
              <DesktopSelect
                ariaLabel={labels.notebookCellLanguage}
                value={codeLanguage}
                placeholder={labels.notebookCellLanguage}
                options={languages.map((language) => ({ value: language, label: language }))}
                onChange={setNewLanguage}
                showDescriptionInTrigger={false}
                popoverPlacement="top"
              />
            )}
            <Button size="sm" variant="secondary" icon={<Icon name="plus" size={13} />} onClick={() => void addCell()} disabled={status.busy !== "" || running}>
              {labels.notebookCellAdd}
            </Button>
            <span className="nb-add-hint">{labels.notebookMarkdownNote}</span>
          </div>
        )}
        <ResourceInspector key={`resources:${sessionId}`} sessionId={sessionId} labels={labels} refreshKey={kernels} />
      </div>

      <Dialog
        open={creating}
        title={labels.notebookNew}
        description={labels.notebookCreateHint}
        onOpenChange={setCreating}
        closeLabel={labels.close}
        footer={
          <>
            <Button size="sm" variant="ghost" onClick={() => setCreating(false)}>{labels.cancel}</Button>
            <Button size="sm" variant="primary" onClick={() => void create()} disabled={status.busy !== ""}>
              {labels.notebookCreate}
            </Button>
          </>
        }
      >
        <TextField
          label={labels.notebookCreateTitle}
          value={title}
          placeholder={labels.notebookUntitled}
          onChange={(event) => setTitle(event.target.value)}
          autoFocus
        />
        {languages.length > 0 && (
          <DesktopSelect
            ariaLabel={labels.notebookCreateLanguage}
            value={createLanguage}
            placeholder={labels.notebookCreateLanguage}
            options={languages.map((language) => ({ value: language, label: language }))}
            onChange={setCreateLanguage}
            showDescriptionInTrigger={false}
            popoverPlacement="bottom"
          />
        )}
      </Dialog>

      <Dialog
        open={confirmDelete}
        title={labels.notebookDelete}
        description={labels.notebookDeleteConfirm}
        onOpenChange={setConfirmDelete}
        closeLabel={labels.close}
        footer={
          <>
            <Button size="sm" variant="ghost" onClick={() => setConfirmDelete(false)}>{labels.cancel}</Button>
            <Button
              size="sm"
              variant="danger"
              onClick={() => {
                setConfirmDelete(false);
                if (notebook) void actions.remove(notebook.id);
              }}
            >
              {labels.notebookDelete}
            </Button>
          </>
        }
      />
    </div>
  );
}

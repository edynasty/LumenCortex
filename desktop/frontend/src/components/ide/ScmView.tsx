/*
 * The IDE's Source Control: the changes of the checkout the IDE works on (module-3-ide/DESIGN.md §4)
 * as VS Code lists them (Staged Changes, Changes), a commit box, and per-file Stage / Unstage / Revert
 * / Open File, and Stage All / Unstage All on a section's head. Every action is Core's, through that checkout's GitEndpoint (the same calls as the
 * Source Control page), and is followed by a fresh status; nothing is optimistic. A row opens that
 * change's diff editor.
 */
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { Change } from "../../workbench/ide/git-status";
import { baseName } from "../../workbench/ide/resources";
import type { GitEndpoint } from "../review/useReviewState";
import type { CheckoutStatus } from "./useCheckoutStatus";

type Props = {
  checkout: CheckoutStatus;
  /** The Git calls of the checkout `checkout` was read from. */
  git: GitEndpoint;
  labels: AppCopy;
  focusRequest: number;
  /** The active diff editor's change: marked in the list. */
  activeChange: { path: string; scope: Change["scope"] } | null;
  onOpenChange: (change: Change, preview: boolean) => void;
  onOpenFile: (path: string) => void;
};

export function ScmView({ checkout, git, labels, focusRequest, activeChange, onOpenChange, onOpenFile }: Props) {
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [revert, setRevert] = useState<Change | null>(null);
  const box = useRef<HTMLTextAreaElement>(null);
  const { staged, unstaged } = checkout.changes;

  useEffect(() => {
    if (focusRequest > 0) box.current?.focus();
  }, [focusRequest]);

  const act = async (run: () => Promise<unknown>, after?: () => void) => {
    setBusy(true);
    try {
      await run();
      setError("");
      after?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      await checkout.refresh();
      setBusy(false);
    }
  };

  const canCommit = staged.length > 0 && message.trim() !== "" && !busy;
  const commit = () => {
    if (canCommit) void act(() => git.commit(message.trim()), () => setMessage(""));
  };
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !event.nativeEvent.isComposing) {
      event.preventDefault();
      commit();
    }
  };

  // A section's bulk action is the listed paths, one Core call each, stopping at the first refusal: it
  // never reaches a file the list did not show (a path Core sees as "." would). A conflict is left to its
  // own row, where staging it is a deliberate "resolved".
  const bulk = (changes: Change[], run: (path: string) => Promise<unknown>) => {
    const paths = changes.filter((change) => change.tone !== "conflict").map((change) => change.path);
    if (paths.length === 0) return undefined;
    return () => void act(async () => { for (const path of paths) await run(path); });
  };

  const section = (title: string, changes: Change[], all?: { label: string; icon: "plus" | "minus"; run?: () => void }) => (
    <div className="ide-scm-section" role="group" aria-label={`${title} (${changes.length})`}>
      <div className="ide-scm-section-head">
        <span>{title}</span>
        <span className="ide-count">{changes.length}</span>
        {all?.run ? (
          <IconButton size="sm" className="ide-scm-all" label={all.label} icon={<Icon name={all.icon} size={13} />} disabled={busy} onClick={all.run} />
        ) : null}
      </div>
      {changes.map((change) => {
        const dir = change.path.slice(0, Math.max(0, change.path.lastIndexOf("/")));
        const active = activeChange?.path === change.path && activeChange.scope === change.scope;
        const deleted = change.tone === "deleted";
        return (
          <div key={`${change.scope}:${change.path}`} className={`ide-scm-row is-${change.tone}${active ? " is-active" : ""}`}>
            <button
              type="button"
              className="ide-scm-open"
              title={change.path}
              aria-current={active ? "true" : undefined}
              onClick={() => onOpenChange(change, true)}
              onDoubleClick={() => onOpenChange(change, false)}
            >
              <Icon name="file" size={14} className="ide-tree-glyph" />
              <span className="ide-scm-name">{baseName(change.path)}</span>
              {dir ? <span className="ide-scm-dir">{dir}</span> : null}
            </button>
            <span className="ide-scm-actions">
              {!deleted ? (
                <IconButton size="sm" label={labels.ideOpenFile} icon={<Icon name="open" size={13} />} onClick={() => onOpenFile(change.path)} />
              ) : null}
              {change.scope === "worktree" && change.tone !== "conflict" ? (
                <IconButton size="sm" label={labels.revert} icon={<Icon name="revert" size={13} />} disabled={busy} onClick={() => setRevert(change)} />
              ) : null}
              {change.scope === "worktree" ? (
                <IconButton size="sm" label={labels.stage} icon={<Icon name="plus" size={13} />} disabled={busy} onClick={() => void act(() => git.stage(change.path))} />
              ) : (
                <IconButton size="sm" label={labels.unstage} icon={<Icon name="minus" size={13} />} disabled={busy} onClick={() => void act(() => git.unstage(change.path))} />
              )}
            </span>
            <span className="ide-change-letter">{change.letter}</span>
          </div>
        );
      })}
    </div>
  );

  return (
    <section className="ide-view" aria-label={labels.sourceControl}>
      <header className="ide-view-head">
        <h2>{labels.sourceControl}</h2>
        <span className="ide-view-actions">
          <IconButton size="sm" label={labels.filesRefresh} icon={<Icon name="refresh" size={14} />} disabled={busy} onClick={() => void checkout.refresh()} />
        </span>
      </header>
      {checkout.error ? (
        <p className="ide-view-note is-error" role="alert">{labels.scmCheckoutReadError}</p>
      ) : null}
      {checkout.stale ? <p className="ide-view-note ide-scm-stale">{labels.ideScmStale}</p> : null}
      {checkout.status?.incomplete && <p className="ide-view-note" role="status">{labels.gitStatusIncomplete}</p>}
      {checkout.error && !checkout.status ? null : (
        <>
          <div className="ide-scm-commit">
            <textarea
              ref={box}
              className="input"
              rows={2}
              value={message}
              placeholder={labels.commitPlaceholder}
              aria-label={labels.commitPlaceholder}
              onChange={(event) => setMessage(event.target.value)}
              onKeyDown={onKeyDown}
            />
            <Button
              variant="primary"
              size="sm"
              icon={<Icon name="commit" size={13} />}
              disabled={!canCommit}
              title={staged.length === 0 ? labels.ideScmCommitDisabled : "⌘↩"}
              onClick={commit}
            >
              {labels.commit}
            </Button>
          </div>
          {error ? <p className="ide-view-note is-error" role="alert">{error}</p> : null}
          {checkout.status && !checkout.status.incomplete && staged.length === 0 && unstaged.length === 0 ? (
            <p className="ide-view-note">{labels.ideScmClean}</p>
          ) : null}
          {!checkout.status && checkout.loading ? <p className="ide-view-note">{labels.filesLoading}</p> : null}
          <div className="ide-scm-list" aria-busy={busy || checkout.loading}>
            {staged.length > 0 ? section(labels.ideScmStaged, staged, { label: labels.ideScmUnstageAll, icon: "minus", run: bulk(staged, git.unstage) }) : null}
            {unstaged.length > 0 ? section(labels.ideScmChanges, unstaged, { label: labels.ideScmStageAll, icon: "plus", run: bulk(unstaged, git.stage) }) : null}
          </div>
        </>
      )}
      <Dialog
        open={revert !== null}
        title={labels.revertTitle}
        description={revert?.tone === "untracked" ? labels.revertUntrackedBody : labels.revertBody}
        closeLabel={labels.cancel}
        onOpenChange={(open) => { if (!open) setRevert(null); }}
        footer={
          <>
            <Button onClick={() => setRevert(null)}>{labels.cancel}</Button>
            <Button
              variant="danger"
              onClick={() => {
                const target = revert;
                setRevert(null);
                if (target) void act(() => git.revert(target.path));
              }}
            >
              {labels.revert}
            </Button>
          </>
        }
      />
    </section>
  );
}

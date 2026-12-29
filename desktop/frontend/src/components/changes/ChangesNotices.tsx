import type { AppCopy } from "../../lib/i18n/app-copy";
import { presentError } from "../../lib/error-presentation";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { ChangesCopy } from "./changes-copy";
import type { ChangedFile, Changes } from "./changes-loader";

/** What went wrong while the files are still shown. */
export function ChangesNotices({ changes, actionError, labels, copy, onDismiss, onRetry }: {
  changes: Changes;
  /** What Core answered to a stage, revert, commit or push. */
  actionError: string;
  labels: AppCopy;
  copy: ChangesCopy;
  onDismiss: () => void;
  onRetry: () => void;
}) {
  return (
    <>
      {actionError && (
        <div className="changes-alert is-bad" role="alert">
          <span>{actionError}</span>
          <IconButton size="sm" label={labels.close} icon={<Icon name="close" size={12} />} onClick={onDismiss} />
        </div>
      )}
      {changes.phase === "ready" && changes.error && (
        <div className="changes-alert" role="status">
          <span title={changes.error}>{copy.staleList}</span>
          <Button size="sm" variant="ghost" onClick={onRetry}>{copy.retry}</Button>
        </div>
      )}
      {changes.incomplete && changes.files.length > 0 && <div className="changes-alert" role="status"><span>{labels.gitStatusIncomplete}</span></div>}
    </>
  );
}

const SKELETON = [[34, [62, 48, 71, 39]], [26, [55, 68, 44, 60, 36]], [41, [50, 64, 33]]] as const;

/** The view without a file: still reading, unreadable, not known whether anything changed, or nothing changed. */
export function ChangesBlank({ changes, staged, labels, copy, onRetry }: { changes: Changes; staged: boolean; labels: AppCopy; copy: ChangesCopy; onRetry: () => void }) {
  if (changes.phase === "loading") {
    return (
      <div className="changes-skeleton" role="status" aria-label={labels.loading}>
        {SKELETON.map(([head, rows]) => (
          <div key={head} className="diff-skeleton">
            <span className="is-head" style={{ width: `${head}%` }} />
            {rows.map((width) => <span key={width} style={{ width: `${width}%` }} />)}
          </div>
        ))}
      </div>
    );
  }
  if (changes.phase === "failed") {
    return (
      <div className="changes-blank" role="alert">
        <strong>{copy.loadFailed}</strong>
        <p>{presentError(labels, changes.error)}</p>
        <Button size="sm" onClick={onRetry}>{copy.retry}</Button>
      </div>
    );
  }
  if (changes.incomplete) {
    return (
      <div className="changes-blank" role="status">
        <Icon name="unknown" size={20} />
        <strong>{labels.gitStatusIncomplete}</strong>
        <Button size="sm" onClick={onRetry}>{copy.retry}</Button>
      </div>
    );
  }
  return (
    <div className="changes-blank">
      <Icon name="changes" size={20} />
      <strong>{staged ? copy.emptyStaged : copy.empty}</strong>
      {!staged && <p>{copy.emptyBody}</p>}
    </div>
  );
}

export function RevertDialog({ path, file, labels, onClose, onRevert }: { path?: string; file?: ChangedFile; labels: AppCopy; onClose: () => void; onRevert: (path: string) => void }) {
  return (
    <Dialog
      open={path !== undefined}
      title={labels.revertTitle}
      description={file?.untracked ? labels.revertUntrackedBody : labels.revertBody}
      closeLabel={labels.cancel}
      onOpenChange={onClose}
      footer={
        <>
          <Button onClick={onClose}>{labels.cancel}</Button>
          <Button variant="danger" onClick={() => { onClose(); if (path !== undefined) onRevert(path); }}>{labels.revert}</Button>
        </>
      }
    >
      {path !== undefined && <p className="mono changes-revert-path">{path}</p>}
    </Dialog>
  );
}

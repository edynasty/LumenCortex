import { useRef } from "react";
import { X } from "lucide-react";
import type { AppCopy } from "../lib/i18n/app-copy";
import { usePresence } from "../components/primitives/usePresence";
import { WorktreeCleanupDialog, type WorktreeCleanupTarget } from "../components/worktree/WorktreeCleanupDialog";
import { NoticeToast, type AppNotice } from "./NoticeToast";

type Props = {
  workspace?: string;
  workspaceGeneration?: number;
  worktreeCleanupTarget: WorktreeCleanupTarget | null;
  error: string;
  notice: AppNotice | null;
  labels: AppCopy;
  onWorktreeCleanupClose: () => void;
  onWorktreeCleanupCompleted: (deletedSessionIds: string[]) => void;
  onCrossWorkspaceDeleted?: (deletedSessionIds: string[], targetWorkspace: string) => void;
  errorActionLabel?: string;
  onErrorAction?: () => void;
  onClearError: () => void;
  onDismissNotice: () => void;
};

export function WorkspaceOverlays({
  workspace,
  workspaceGeneration,
  worktreeCleanupTarget,
  error,
  notice,
  labels,
  onWorktreeCleanupClose,
  onWorktreeCleanupCompleted,
  onCrossWorkspaceDeleted,
  errorActionLabel,
  onErrorAction,
  onClearError,
  onDismissNotice,
}: Props) {
  // The toast keeps its last message while it plays its exit.
  const { present, state } = usePresence(Boolean(error));
  const last = useRef({ error, errorActionLabel, onErrorAction });
  if (error) last.current = { error, errorActionLabel, onErrorAction };
  const shown = error ? { error, errorActionLabel, onErrorAction } : last.current;
  return (
    <>
      <WorktreeCleanupDialog
        workspace={workspace}
        workspaceGeneration={workspaceGeneration}
        target={worktreeCleanupTarget}
        labels={labels}
        onClose={onWorktreeCleanupClose}
        onCompleted={onWorktreeCleanupCompleted}
        onCrossWorkspaceDeleted={onCrossWorkspaceDeleted}
      />

      {/* Both toasts share the main pane's bottom centre: the notice above, the error below (DESIGN §3.8). */}
      <div className="toast-stack">
        <NoticeToast notice={notice} closeLabel={labels.close} onDismiss={onDismissNotice} />
        {present && (
          <div className="error-toast" role="alert" data-state={state} {...(error ? {} : { inert: "" })}>
            <strong>{labels.error}</strong>
            <div className="error-toast-copy">
              <span>{shown.error}</span>
              {shown.errorActionLabel && shown.onErrorAction && (
                <button className="error-toast-action" type="button" onClick={shown.onErrorAction}>
                  {shown.errorActionLabel}
                </button>
              )}
            </div>
            <button className="error-toast-close" type="button" onClick={onClearError} aria-label={labels.close}>
              <X size={14} strokeWidth={1.7} aria-hidden />
            </button>
          </div>
        )}
      </div>
    </>
  );
}

import { useRef, type Dispatch, type FormEvent, type SetStateAction } from "react";
import { forgetPausePlans } from "../../lib/agent-pause-points";
import { bridge } from "../../lib/bridge";
import type { Session, SessionUIPatch, WorkspaceState } from "../../types";
import type { WorktreeCleanupTarget } from "../../components/worktree/WorktreeCleanupDialog";

type Options = {
  /** The open project: a batch that outlives it must not write its sessions into the next one. */
  workspace: string;
  selectedSessionId: string;
  busy: boolean;
  command: string;
  setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>;
  /** Closes or drops the open tabs of threads that were deleted or archived. */
  closeSessionTabs: (sessionIds: string[], mode: "deleted" | "archived") => void;
  setBusy: Dispatch<SetStateAction<boolean>>;
  setError: Dispatch<SetStateAction<string>>;
  setWorktreeCleanupTarget: Dispatch<SetStateAction<WorktreeCleanupTarget | null>>;
  refreshCurrent: (sessionId?: string) => Promise<void>;
  resetSessionRuntime: () => void;
};

export function useSessionMaintenanceActions({
  workspace,
  selectedSessionId,
  busy,
  command,
  setWorkspaceState,
  closeSessionTabs,
  setBusy,
  setError,
  setWorktreeCleanupTarget,
  refreshCurrent,
  resetSessionRuntime,
}: Options) {
  // The batch reads the project and workspace generation at each Core reply: the render's value is
  // stale inside async loops, and workspaceGen distinguishes A -> B -> A switches (R3 C2).
  const openWorkspace = useRef(workspace);
  const workspaceGenRef = useRef(0);
  if (openWorkspace.current !== workspace) {
    openWorkspace.current = workspace;
    workspaceGenRef.current += 1;
  }

  // The session is the inspector's subject, which a pin can keep on a session other than the one in front.
  async function runShell(event: FormEvent<HTMLFormElement>, sessionId: string) {
    event.preventDefault();
    if (!sessionId || !command.trim() || busy) return;
    setBusy(true);
    setError("");
    try {
      await bridge.runShell(sessionId, command.trim());
      await refreshCurrent(sessionId);
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  // Core removed the worktree or deleted the session (and its finished subagents).
  // The session list and every runtime binding are reloaded from Core, scoped to the workspace and
  // generation where the operation committed so a late receipt after A -> B never mutates B, and an
  // A(gen 1) refresh returning after A -> B -> A(gen 3) never overwrites fresh A state (SR-04, R3 C2/C3).
  async function completeWorktreeCleanup(deletedSessionIds: string[], completedWorkspace?: string) {
    const project = completedWorkspace || openWorkspace.current;
    // Late receipt for an earlier workspace after switching away: do not touch the active workspace's
    // dialogs, tabs, live state, or error toast (All Sessions tombstones already recorded it for `project`).
    if (project && openWorkspace.current && project !== openWorkspace.current) {
      forgetPausePlans(deletedSessionIds);
      return;
    }
    const opGen = workspaceGenRef.current;
    setWorktreeCleanupTarget((current) =>
      current && deletedSessionIds.includes(current.sessionId) ? null : current,
    );
    if (deletedSessionIds.length > 0) {
      const gone = new Set(deletedSessionIds);
      // Immediately prune confirmed deletions from the active workspace's live window so even if
      // bridge.state() is slow or fails, deleted rows never remain visible (R2-SOL-05 / R3 C3).
      setWorkspaceState((current) =>
        current.workspace === project
          ? {
              ...current,
              sessions: current.sessions.filter((session) => !gone.has(session.id)),
              activeRuns: current.activeRuns.filter((run) => !gone.has(run.sessionId)),
            }
          : current,
      );
    }
    closeSessionTabs(deletedSessionIds, "deleted");
    forgetPausePlans(deletedSessionIds);
    if (deletedSessionIds.includes(selectedSessionId)) {
      resetSessionRuntime();
    }
    try {
      const next = await bridge.state();
      if (
        openWorkspace.current === project &&
        workspaceGenRef.current === opGen &&
        (!project || !next.workspace || next.workspace === project)
      ) {
        setWorkspaceState(next);
      }
    } catch (err) {
      if (openWorkspace.current === project && workspaceGenRef.current === opGen) {
        setError(String(err));
      }
    }
  }

  async function updateSessionUI(sessionId: string, patch: SessionUIPatch) {
    setError("");
    try {
      const updated = await bridge.updateSessionUI(sessionId, patch);
      // The write stands; without the row read after it the state is read again instead of guessing the row.
      if (updated.session) setWorkspaceState((current) => withUpdatedSession(current, updated.session!));
      else setWorkspaceState(await bridge.state());
      if (patch.archived === true) {
        closeSessionTabs([sessionId], "archived");
        if (selectedSessionId === sessionId) resetSessionRuntime();
      }
    } catch (err) {
      setError(String(err));
    }
  }

  /**
   * A batch from All Sessions (module-2-agents DESIGN §3.8): Core has no batch call, so one
   * UpdateSessionUI after another. Each result reaches the app's sessions at once; a refusal is
   * reported with Core's reason instead of interrupting the rest. Archiving closes the sessions' tabs.
   */
  async function updateSessionsUI(sessionIds: readonly string[], patch: SessionUIPatch, onProgress?: (done: number) => void) {
    const project = openWorkspace.current;
    const done: string[] = [];
    const failed: { id: string; error: string }[] = [];
    let unread = false;
    for (const sessionId of sessionIds) {
      try {
        const updated = await bridge.updateSessionUI(sessionId, patch);
        done.push(sessionId);
        const row = updated.session;
        if (!row) unread = true;
        // The state decides, not the render: another project opened while this ran (useWorkspaceController
        // replaces the state wholesale), and its sessions are not the open project's to list.
        else setWorkspaceState((current) => current.workspace === project ? withUpdatedSession(current, row) : current);
      } catch (err) {
        failed.push({ id: sessionId, error: errorText(err) });
      }
      onProgress?.(done.length + failed.length);
    }
    // The tabs are the workbench's, per project: after a switch these ids are not on screen anyway.
    if (openWorkspace.current !== project) return { done, failed };
    // A write whose row could not be read back: the state is read once instead of guessing that row.
    if (unread) {
      await bridge.state().then(
        (next) => setWorkspaceState((current) => current.workspace === project ? next : current),
        (err: unknown) => setError(errorText(err)),
      );
    }
    if (patch.archived === true && done.length > 0) {
      closeSessionTabs(done, "archived");
      if (done.includes(selectedSessionId)) resetSessionRuntime();
    }
    return { done, failed };
  }

  async function reconcileWorkspaceState(sessionId: string) {
    const project = openWorkspace.current;
    const opGen = workspaceGenRef.current;
    try {
      const next = await bridge.state();
      if (
        openWorkspace.current === project &&
        workspaceGenRef.current === opGen &&
        (!project || !next.workspace || next.workspace === project)
      ) {
        setWorkspaceState(next);
      }
      if (openWorkspace.current === project && workspaceGenRef.current === opGen && sessionId === selectedSessionId) {
        await refreshCurrent(sessionId).catch(() => undefined);
      }
    } catch {
      // Callers keep their existing error/unknown display when reconciliation cannot read Core.
    }
  }

  return {
    runShell,
    completeWorktreeCleanup,
    updateSessionUI,
    updateSessionsUI,
    reconcileWorkspaceState,
  };
}

/**
 * Core moves updated_at with every patch, so the session is now its most recent one: an older session
 * patched from All Sessions joins the front of the window, as Core's next state would put it.
 */
function withUpdatedSession(current: WorkspaceState, updated: Session): WorkspaceState {
  return {
    ...current,
    sessions: current.sessions.some((session) => session.id === updated.id)
      ? current.sessions.map((session) => session.id === updated.id ? updated : session)
      : [updated, ...current.sessions],
  };
}

/** A bridge rejection as one line: Wails passes Go's error text as a string. */
function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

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
  // The batch reads the project at each Core reply: the render's value is stale inside the loop.
  const openWorkspace = useRef(workspace);
  openWorkspace.current = workspace;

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
  // The session list and every runtime binding are reloaded from Core.
  async function completeWorktreeCleanup(deletedSessionIds: string[]) {
    setWorktreeCleanupTarget(null);
    closeSessionTabs(deletedSessionIds, "deleted");
    forgetPausePlans(deletedSessionIds);
    if (deletedSessionIds.includes(selectedSessionId)) {
      resetSessionRuntime();
    }
    try {
      setWorkspaceState(await bridge.state());
    } catch (err) {
      setError(String(err));
    }
  }

  async function updateSessionUI(sessionId: string, patch: SessionUIPatch) {
    setError("");
    try {
      const updated = await bridge.updateSessionUI(sessionId, patch);
      setWorkspaceState((current) => withUpdatedSession(current, updated));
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
    for (const sessionId of sessionIds) {
      try {
        const updated = await bridge.updateSessionUI(sessionId, patch);
        done.push(sessionId);
        // The state decides, not the render: another project opened while this ran (useWorkspaceController
        // replaces the state wholesale), and its sessions are not the open project's to list.
        setWorkspaceState((current) => current.workspace === project ? withUpdatedSession(current, updated) : current);
      } catch (err) {
        failed.push({ id: sessionId, error: errorText(err) });
      }
      onProgress?.(done.length + failed.length);
    }
    // The tabs are the workbench's, per project: after a switch these ids are not on screen anyway.
    if (openWorkspace.current !== project) return { done, failed };
    if (patch.archived === true && done.length > 0) {
      closeSessionTabs(done, "archived");
      if (done.includes(selectedSessionId)) resetSessionRuntime();
    }
    return { done, failed };
  }

  return {
    runShell,
    completeWorktreeCleanup,
    updateSessionUI,
    updateSessionsUI,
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

import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { RuntimeKind, WorktreeHandoffPlan } from "../../types";

type Options = {
  sessionId: string;
  runtimeKind: RuntimeKind;
  revision: number;
  agentRunning: boolean;
  appliedLabel: string;
  onAfterApply: () => Promise<void>;
};

type Held = {
  sessionId: string;
  plan: WorktreeHandoffPlan | null;
  loading: boolean;
  notice: string;
  readError: string;
  applyError: string;
};

const none = (sessionId: string): Held => ({ sessionId, plan: null, loading: false, notice: "", readError: "", applyError: "" });

/**
 * A worktree session's handoff plan and its Apply. What the hook holds is tagged with the session it was
 * read for and shown only while that session is current, and a reply for an earlier session is dropped:
 * nothing shows, or offers to apply, another session's plan, not even for one frame after a switch. A
 * failed read (`readError`) and a failed Apply (`applyError`) are kept apart: the plan is unknown after
 * the first, not after the second.
 */
export function useWorktreeHandoff({
  sessionId,
  runtimeKind,
  revision,
  agentRunning,
  appliedLabel,
  onAfterApply,
}: Options) {
  const [held, setHeld] = useState<Held>(() => none(sessionId));
  // An Apply in flight disables Apply everywhere in this view, whichever session is in front: Core
  // serializes Applies on the main checkout, and a second click would only be refused.
  const [busy, setBusy] = useState(false);
  const current = useRef(sessionId);
  current.current = sessionId;

  const update = useCallback((id: string, patch: Partial<Held>) => {
    if (current.current !== id) return;
    setHeld((prev) => ({ ...(prev.sessionId === id ? prev : none(id)), ...patch }));
  }, []);

  const reads = useRef(0);
  const refresh = useCallback(async () => {
    const read = ++reads.current;
    const id = sessionId;
    if (runtimeKind !== "worktree") {
      update(id, { plan: null, readError: "", loading: false });
      return;
    }
    update(id, { loading: true });
    try {
      const plan = await bridge.worktreeHandoffPlan(id);
      if (read === reads.current) update(id, { plan, readError: "", loading: false });
    } catch (err) {
      if (read === reads.current) update(id, { readError: String(err), loading: false });
    }
  }, [runtimeKind, sessionId, update]);

  // Re-read after the view's own actions (revision) and when a run starts or ends: the run commits.
  useEffect(() => {
    void refresh();
  }, [refresh, revision, agentRunning]);

  // A commit made outside the app can turn an empty (and therefore hidden) handoff into an action.
  useEffect(() => {
    if (runtimeKind !== "worktree") return;
    window.addEventListener("focus", refresh);
    return () => window.removeEventListener("focus", refresh);
  }, [runtimeKind, refresh]);

  async function apply() {
    if (runtimeKind !== "worktree" || busy || agentRunning) return;
    const id = sessionId;
    setBusy(true);
    update(id, { applyError: "", notice: "" });
    try {
      const result = await bridge.applySessionWorktree(id);
      update(id, { notice: result.action.output || result.targetHead || appliedLabel });
      await onAfterApply();
      await refresh();
    } catch (err) {
      update(id, { applyError: String(err) });
    } finally {
      setBusy(false);
    }
  }

  const mine = held.sessionId === sessionId && runtimeKind === "worktree" ? held : none(sessionId);
  return {
    plan: mine.plan,
    loading: mine.loading,
    busy,
    notice: mine.notice,
    readError: mine.readError,
    applyError: mine.applyError,
    refresh,
    apply,
  };
}

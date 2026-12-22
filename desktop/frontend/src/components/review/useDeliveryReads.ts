import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { ChecksInfo, GitStatus, RuntimeKind, TaskStateInfo, WorktreeConflictReport, WorktreeInspection } from "../../types";
import type { Read } from "./delivery-model";

export type DeliveryReads = {
  worktree: Read<WorktreeInspection>;
  checkout: Read<GitStatus>;
  conflicts: Read<WorktreeConflictReport>;
  checks: Read<ChecksInfo>;
  task: Read<TaskStateInfo>;
};

type Value<R> = R extends { state: "ok"; value: infer V } ? V : never;

const LOADING = { state: "loading" } as const;
const NONE: DeliveryReads = { worktree: LOADING, checkout: LOADING, conflicts: LOADING, checks: LOADING, task: LOADING };

type Options = {
  sessionId: string;
  runtimeKind: RuntimeKind;
  /** The Changes view's reload counter: bumps after stage, unstage, revert, commit, push and Apply. */
  revision: number;
  /** Re-read when a run starts or ends: the completion gate runs checks and moves obligations. */
  running: boolean;
};

/**
 * The Core reads behind the delivery checklist (module-2-agents DESIGN §7), each settled on its own so
 * one failure makes one item unknown. What is held is tagged with the session (and runtime kind) it was
 * read for: another session shows "loading" until its own replies arrive. Re-reading the same session
 * keeps the previous answers on screen until the new ones replace them, and a reply from a superseded
 * read is dropped.
 */
export function useDeliveryReads({ sessionId, runtimeKind, revision, running }: Options) {
  const key = `${runtimeKind}:${sessionId}`;
  const [held, setHeld] = useState<{ key: string; reads: DeliveryReads }>({ key: "", reads: NONE });
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    if (!sessionId) return;
    let live = true;
    const put = <K extends keyof DeliveryReads>(name: K, read: DeliveryReads[K]) => {
      if (!live) return;
      setHeld((prev) => ({ key, reads: { ...(prev.key === key ? prev.reads : NONE), [name]: read } }));
    };
    const settle = <K extends keyof DeliveryReads>(name: K, promise: Promise<Value<DeliveryReads[K]>>) => {
      promise.then(
        (value) => put(name, { state: "ok", value } as DeliveryReads[K]),
        (error: unknown) => put(name, { state: "error", error: String(error) } as DeliveryReads[K]),
      );
    };
    if (runtimeKind === "worktree") settle("worktree", bridge.inspectSessionWorktree(sessionId));
    else settle("checkout", bridge.sessionGitStatus(sessionId));
    settle("conflicts", bridge.worktreeConflicts());
    settle("checks", bridge.sessionChecks(sessionId));
    settle("task", bridge.taskState(sessionId));
    return () => {
      live = false;
    };
  }, [key, sessionId, runtimeKind, revision, running, nonce]);

  return {
    reads: held.key === key ? held.reads : NONE,
    refresh: () => setNonce((value) => value + 1),
  };
}

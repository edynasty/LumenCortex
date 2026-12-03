/*
 * Approving a workflow gate where the session is listed (module-2-agents DESIGN §5): the inbox and the
 * home page's "Needs you". For each session stopped at a gate it reads Core's workflow summary once per
 * change of the session (its `updatedAt`), and approves through the same function as the conversation's
 * approval card (lib/workflow-gate.ts). Nothing here decides whether a run continues: Core's reply does.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { isStartOutcomeUnknown } from "../../lib/start-refusal";
import { approveGateAndContinue, GateStartError, pendingHumanGates } from "../../lib/workflow-gate";
import type { AgentConfig, Session, WorkflowGateSummary, WorkflowSummary } from "../../types";
import type { SessionEntry } from "./sessions-model";

export type GateRow = {
  /** The human gate the row approves: Core's first pending one. Absent while unread, when the read failed, or when none is pending. */
  gate?: WorkflowGateSummary;
  /** Human gates still pending after this one. */
  more: number;
  /** "approving" while Core is asked; "done" once a run was started, and the row is on its way out. */
  state: "idle" | "approving" | "done";
  /**
   * The last attempt's failure; `approved` when Core recorded the approval and only the Start failed.
   * `unknown` when the Start's outcome is unknown: the run may have started (HB-D07).
   */
  failure?: { approved: boolean; message: string; unknown?: boolean };
};

export type GateApprovals = {
  /** The row's gate state, for a session stopped at a gate; undefined for any other. */
  row: (sessionId: string) => GateRow | undefined;
  approve: (sessionId: string) => void;
};
type Action = Pick<GateRow, "state" | "failure" | "gate">;

export function useGateApprovals(
  entries: readonly SessionEntry[],
  config: (session: Session) => AgentConfig,
  onReconcileState?: (sessionId: string) => Promise<void> | void,
  workspace = "",
  workspaceGeneration = 0,
): GateApprovals {
  const gated = entries.filter((entry) => entry.phase === "gate");
  const ownerKey = `${workspace}\0${workspaceGeneration}`;
  const key = `${ownerKey}||${gated.map((entry) => `${entry.session.id}@${entry.session.updatedAt}`).join("|")}`;
  const ownerRef = useRef({ workspace, workspaceGeneration, epoch: 1 });
  if (ownerRef.current.workspace !== workspace || ownerRef.current.workspaceGeneration !== workspaceGeneration) {
    ownerRef.current = { workspace, workspaceGeneration, epoch: ownerRef.current.epoch + 1 };
  }
  const sessions = useRef(new Map<string, Session>());
  sessions.current = new Map(gated.map((entry) => [entry.session.id, entry.session]));
  const configRef = useRef(config);
  configRef.current = config;
  const reconcileRef = useRef(onReconcileState);
  reconcileRef.current = onReconcileState;

  // Core's summary per session, as last read: a gate is approved from the summary it was shown in.
  const [reads, setReads] = useState<ReadonlyMap<string, WorkflowSummary | null>>(new Map());
  const [actions, setActions] = useState<ReadonlyMap<string, Action>>(new Map());
  const inFlight = useRef(new Set<string>());
  const lastOwnerKeyRef = useRef(ownerKey);

  useEffect(() => {
    const workspaceChanged = lastOwnerKeyRef.current !== ownerKey;
    lastOwnerKeyRef.current = ownerKey;
    const reqEpoch = ownerRef.current.epoch;
    const ids = [...sessions.current.keys()];
    if (workspaceChanged) {
      inFlight.current.clear();
      setReads(new Map());
      setActions(new Map());
    } else {
      const keep = <T,>(map: ReadonlyMap<string, T>) => new Map([...map].filter(([id]) => ids.includes(id)));
      setReads(keep);
      setActions(keep);
    }
    let cancelled = false;
    for (const id of ids) {
      // A failed read leaves no gate to approve: the row then only opens the session (DESIGN §5).
      bridge.workflowSummary(id)
        .catch(() => null)
        .then((summary) => {
          // A read begun before an approval in progress or from another workspace generation must be ignored.
          if (cancelled || ownerRef.current.epoch !== reqEpoch || inFlight.current.has(id)) return;
          const gates = pendingHumanGates(summary);
          setReads((current) => new Map(current).set(id, summary));
          setActions((current) => {
            const action = current.get(id);
            if (!action || action.state === "approving" || action.gate?.id === gates[0]?.id) return current;
            const next = new Map(current);
            next.delete(id);
            return next;
          });
        });
    }
    return () => {
      cancelled = true;
    };
  }, [key, ownerKey]);

  const setAction = (id: string, action: Action) => setActions((current) => new Map(current).set(id, action));

  const approve = useCallback((sessionId: string) => {
    const session = sessions.current.get(sessionId);
    const shown = reads.get(sessionId);
    const gate = pendingHumanGates(shown)[0];
    if (!session || !shown || !gate || inFlight.current.has(sessionId)) return;
    const reqEpoch = ownerRef.current.epoch;
    const stillOwner = () => ownerRef.current.epoch === reqEpoch && sessions.current.has(sessionId);
    inFlight.current.add(sessionId);
    // The row keeps naming this gate while Core is asked and while it fades out.
    setAction(sessionId, { state: "approving", gate });
    let approved: WorkflowSummary | null = null;
    approveGateAndContinue(sessionId, shown, gate.id, () => configRef.current(session), (summary) => {
      approved = summary;
      if (!stillOwner()) return;
      // Another human gate: the row stays and names it.
      if (pendingHumanGates(summary).length > 0) setReads((current) => new Map(current).set(sessionId, summary));
    })
      .then(({ started }) => {
        if (!stillOwner()) return;
        setAction(sessionId, started ? { state: "done", gate } : { state: "idle" });
      })
      .catch((err: unknown) => {
        const left = err instanceof GateStartError ? err.summary : approved;
        const message = err instanceof GateStartError ? String(err.cause) : String(err);
        const unknown = err instanceof GateStartError ? err.unknown : (left !== null && isStartOutcomeUnknown(message));
        if (!stillOwner()) return;
        if (unknown && left) {
          // Approved, and the Start's outcome is unknown: the run may have started. Reconcile BOTH
          // Core's workflow summary AND authoritative workspace/session/run state (SR-05) without
          // re-sending either the approval or the Start.
          setReads((current) => new Map(current).set(sessionId, left));
          void bridge.workflowSummary(sessionId)
            .then((summary) => {
              if (stillOwner()) setReads((current) => new Map(current).set(sessionId, summary));
            })
            .catch(() => undefined);
          if (reconcileRef.current) {
            void Promise.resolve(reconcileRef.current(sessionId)).catch(() => undefined);
          } else if (typeof bridge.state === "function") {
            void bridge.state().catch(() => undefined);
          }
        } else if (left) {
          // Approved but not started: Core keeps the approval, so there is nothing left to approve here.
          setReads((current) => new Map(current).set(sessionId, left));
          void Promise.resolve(reconcileRef.current?.(sessionId)).catch(() => undefined);
        } else {
          // Refused: the row may have shown a summary Core no longer holds, so the next attempt needs
          // the current one.
          void bridge.workflowSummary(sessionId)
            .then((summary) => {
              if (stillOwner()) setReads((current) => new Map(current).set(sessionId, summary));
            })
            .catch(() => undefined);
        }
        // The gate this attempt was about stays with the failure, so a later read can tell whether the
        // row is still about it (keep the message) or has moved on to another one (drop it).
        setAction(sessionId, { state: "idle", gate, failure: { approved: left !== null, message, unknown } });
      })
      .finally(() => {
        if (ownerRef.current.epoch === reqEpoch) inFlight.current.delete(sessionId);
      });
  }, [reads]);

  const row = useCallback((sessionId: string): GateRow | undefined => {
    if (!sessions.current.has(sessionId)) return undefined;
    const gates = pendingHumanGates(reads.get(sessionId));
    const action = actions.get(sessionId);
    const busy = action && action.state !== "idle";
    return {
      gate: busy ? action.gate : gates[0],
      more: action?.state === "done" ? 0 : Math.max(0, gates.length - 1),
      state: action?.state ?? "idle",
      failure: action?.failure,
    };
  }, [reads, actions]);

  return { row, approve };
}

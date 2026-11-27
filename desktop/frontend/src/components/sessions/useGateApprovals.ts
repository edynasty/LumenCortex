/*
 * Approving a workflow gate where the session is listed (module-2-agents DESIGN §5): the inbox and the
 * home page's "Needs you". For each session stopped at a gate it reads Core's workflow summary once per
 * change of the session (its `updatedAt`), and approves through the same function as the conversation's
 * approval card (lib/workflow-gate.ts). Nothing here decides whether a run continues: Core's reply does.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { approveGateAndContinue, pendingHumanGates } from "../../lib/workflow-gate";
import type { AgentConfig, Session, WorkflowGateSummary } from "../../types";
import type { SessionEntry } from "./sessions-model";

export type GateRow = {
  /** The human gate the row approves: Core's first pending one. Absent while unread, when the read failed, or when none is pending. */
  gate?: WorkflowGateSummary;
  /** Human gates still pending after this one. */
  more: number;
  /** "approving" while Core is asked; "done" once a run was started, and the row is on its way out. */
  state: "idle" | "approving" | "done";
  /** The last attempt's failure; `approved` when Core recorded the approval and only the Start failed. */
  failure?: { approved: boolean; message: string };
};

export type GateApprovals = {
  /** The row's gate state, for a session stopped at a gate; undefined for any other. */
  row: (sessionId: string) => GateRow | undefined;
  approve: (sessionId: string) => void;
};
type Action = Pick<GateRow, "state" | "failure" | "gate">;

export function useGateApprovals(entries: readonly SessionEntry[], config: (session: Session) => AgentConfig): GateApprovals {
  const gated = entries.filter((entry) => entry.phase === "gate");
  const key = gated.map((entry) => `${entry.session.id}@${entry.session.updatedAt}`).join("|");
  const sessions = useRef(new Map<string, Session>());
  sessions.current = new Map(gated.map((entry) => [entry.session.id, entry.session]));
  const configRef = useRef(config);
  configRef.current = config;

  const [reads, setReads] = useState<ReadonlyMap<string, WorkflowGateSummary[]>>(new Map());
  const [actions, setActions] = useState<ReadonlyMap<string, Action>>(new Map());
  const inFlight = useRef(new Set<string>());

  useEffect(() => {
    const ids = [...sessions.current.keys()];
    const keep = <T,>(map: ReadonlyMap<string, T>) => new Map([...map].filter(([id]) => ids.includes(id)));
    setReads(keep);
    setActions(keep);
    let cancelled = false;
    for (const id of ids) {
      // A failed read leaves no gate to approve: the row then only opens the session (DESIGN §5).
      bridge.workflowSummary(id)
        .then((summary) => pendingHumanGates(summary))
        .catch(() => [])
        .then((gates) => {
          // A read begun before an approval in progress would bring the approved gate back.
          if (cancelled || inFlight.current.has(id)) return;
          setReads((current) => new Map(current).set(id, gates));
          setActions((current) => {
            const action = current.get(id);
            // The row's last action was about another gate: an approval that started a run which then
            // stopped at a new one, or a failure of an attempt on a gate Core no longer lists. The row
            // is not on its way out and must not keep showing what happened to that gate: it is a
            // fresh decision (DESIGN §5). A read that repeats the action's own gate is a read taken
            // before the approval landed, and leaves it alone.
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
  }, [key]);

  const setAction = (id: string, action: Action) => setActions((current) => new Map(current).set(id, action));

  const approve = useCallback((sessionId: string) => {
    const session = sessions.current.get(sessionId);
    const gate = reads.get(sessionId)?.[0];
    if (!session || !gate || inFlight.current.has(sessionId)) return;
    inFlight.current.add(sessionId);
    // The row keeps naming this gate while Core is asked and while it fades out.
    setAction(sessionId, { state: "approving", gate });
    let left: WorkflowGateSummary[] | null = null;
    approveGateAndContinue(sessionId, gate.id, () => configRef.current(session), (summary) => {
      left = pendingHumanGates(summary);
      // Another human gate: the row stays and names it.
      if (left.length > 0) setReads((current) => new Map(current).set(sessionId, left!));
    })
      .then(({ started }) => setAction(sessionId, started ? { state: "done", gate } : { state: "idle" }))
      .catch((err: unknown) => {
        // Approved but not started: Core keeps the approval, so there is nothing left to approve here.
        if (left) setReads((current) => new Map(current).set(sessionId, left!));
        // The gate this attempt was about stays with the failure, so a later read can tell whether the
        // row is still about it (keep the message) or has moved on to another one (drop it).
        setAction(sessionId, { state: "idle", gate, failure: { approved: left !== null, message: String(err) } });
      })
      .finally(() => inFlight.current.delete(sessionId));
  }, [reads]);

  const row = useCallback((sessionId: string): GateRow | undefined => {
    if (!sessions.current.has(sessionId)) return undefined;
    const gates = reads.get(sessionId) ?? [];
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

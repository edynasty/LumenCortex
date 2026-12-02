import type { AgentConfig, WorkflowGateSummary, WorkflowSummary } from "../types";
import { startAgentRun } from "./agent-pause-points";
import { bridge } from "./bridge";

/**
 * Workflow human gates (Core v0.1.4's one way a run waits for a person; module-2-agents
 * CAPABILITY_INVENTORY §2.5). The conversation's approval card and the inbox both approve through
 * `approveGateAndContinue`, so the two cannot drift apart on when a run resumes.
 */

/** The human gates still waiting for a person, in Core's order. Condition gates are Core's to settle. */
export function pendingHumanGates(summary: WorkflowSummary | null | undefined): WorkflowGateSummary[] {
  return (summary?.pendingGates ?? []).filter((gate) => gate.type === "human");
}

export type GateApproval = {
  /** Core's summary after the approval. */
  summary: WorkflowSummary;
  /** Whether a run was started: only when Core reports no human gate left. */
  started: boolean;
};

/**
 * Approves one human gate of `shown`, the summary the person approved from, then starts the session
 * again when Core reports that no human gate is left. Core decides the gate only in the state `shown`
 * was read at; if the workflow, its revision or the run changed since, the approval is refused and
 * nothing is written (the caller reads the summary again). Core leaves the session in `waiting_gate` after an approval and releases the run lock; the
 * host has to Start it (Core `runtime/agent.go` ApproveWorkflowGate). The Start carries no input: the
 * run continues the session where the gate stopped it.
 *
 * `config` is read only when a run is started. `onApproved` runs between the approval and the Start
 * (the conversation shows the new summary before the run begins). A failed approval throws before
 * anything is started; a failed Start throws after the approval stands, as Core recorded it.
 */
export async function approveGateAndContinue(
  sessionId: string,
  shown: WorkflowSummary,
  gateId: string,
  config: () => AgentConfig,
  onApproved?: (summary: WorkflowSummary) => Promise<void> | void,
): Promise<GateApproval> {
  const summary = await bridge.approveWorkflowGate(sessionId, gateId, shown);
  await onApproved?.(summary);
  if (pendingHumanGates(summary).length > 0) return { summary, started: false };
  await startAgentRun(sessionId, config());
  return { summary, started: true };
}

import type { AgentConfig, WorkflowGateSummary, WorkflowSummary } from "../types";
import { startAgentRun } from "./agent-pause-points";
import { bridge } from "./bridge";
import { isStartOutcomeUnknown } from "./start-refusal";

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
  /** Explicit lifecycle phase reached once approval committed (SR-05). */
  phase: "approval_committed" | "start_accepted";
  /** Non-fatal error thrown by the display-side `onApproved` callback; never turns into approval rejection. */
  refreshError?: unknown;
};

/**
 * Thrown ONLY after `approveWorkflowGate` ALREADY committed on Core and the subsequent `startAgentRun`
 * failed or returned `StartOutcomeUnknown` (SR-05). Callers must keep `summary` (the committed approval),
 * never re-send the approval, and reconcile authoritative workspace/session state when `unknown` is true.
 */
export class GateStartError extends Error {
  readonly summary: WorkflowSummary;
  readonly unknown: boolean;
  readonly cause: unknown;

  constructor(summary: WorkflowSummary, cause: unknown, unknown: boolean) {
    super(cause instanceof Error ? cause.message : String(cause));
    this.name = "GateStartError";
    this.summary = summary;
    this.cause = cause;
    this.unknown = unknown;
  }
}

/**
 * Approves one human gate of `shown`, the summary the person approved from, then starts the session
 * again when Core reports that no human gate is left. Core decides the gate only in the state `shown`
 * was read at; if the workflow, its revision or the run changed since, the approval is refused and
 * nothing is written (the caller reads the summary again). Core leaves the session in `waiting_gate` after an approval and releases the run lock; the
 * host has to Start it (Core `runtime/agent.go` ApproveWorkflowGate). The Start carries no input: the
 * run continues the session where the gate stopped it.
 *
 * `config` is read only when a run is started. `onApproved` runs between the approval and the Start
 * (the conversation shows the new summary before the run begins); a display refresh failure inside
 * `onApproved` is captured in `refreshError` and NEVER aborts Start or masquerades as approval rejection
 * (SR-05). A failed approval throws directly before anything is started; a failed or unknown Start throws
 * `GateStartError` after the approval stands, as Core recorded it.
 */
export async function approveGateAndContinue(
  sessionId: string,
  shown: WorkflowSummary,
  gateId: string,
  config: () => AgentConfig,
  onApproved?: (summary: WorkflowSummary) => Promise<void> | void,
): Promise<GateApproval> {
  const summary = await bridge.approveWorkflowGate(sessionId, gateId, shown);
  let refreshError: unknown;
  try {
    await onApproved?.(summary);
  } catch (err) {
    refreshError = err;
  }
  if (pendingHumanGates(summary).length > 0) {
    return { summary, started: false, phase: "approval_committed", refreshError };
  }
  try {
    await startAgentRun(sessionId, config());
  } catch (startErr) {
    throw new GateStartError(summary, startErr, isStartOutcomeUnknown(String(startErr)));
  }
  return { summary, started: true, phase: "start_accepted", refreshError };
}

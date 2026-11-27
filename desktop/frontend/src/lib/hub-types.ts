import type { RuntimeEvent } from "../types";

/** The root's task DAG, as Core's Hub View projects it. */
export type HubTaskSpec = { id: string; goal: string; dependsOn?: string[]; agent?: string };
export type HubTaskLease = {
  rootId: string;
  unitId: string;
  holder: string;
  leaseId: string;
  expiresAt: string;
  updatedAt: string;
  expired?: boolean;
};
export type HubTask = HubTaskSpec & {
  taskId?: string;
  state: string;
  workerId?: string;
  verification?: string;
  error?: string;
  lease?: HubTaskLease;
};

/** A run's recorded usage; cost is unknown because Core does not persist a price per request. */
export type HubSpend = {
  requests: number;
  promptTokens: number;
  completionTokens: number;
  totalTokens: number;
  costKnown: boolean;
};
export type HubBoundary = {
  event: string;
  step?: number;
  tool?: string;
  toolCallId?: string;
  agent?: string;
  failed?: boolean;
  denied?: boolean;
};
export type HubCurrentTool = { name: string; toolCallId?: string };
export type HubDebugSession = { runId?: string; state?: string; revision?: number; reason?: string };
export type HubEvalKernel = { language: string; runtimeId: string; state: string; generation: number; alive: boolean; createdAt: string };
export type HubJob = { jobId: string; source: string; state: string; command: string; exitCode?: number; error?: string };
export type HubPause = { runId: string; reason?: string; boundary?: string; step?: number; pausedAt: string };

/** One agent of the Hub tree. Core carries metadata only: no goal body, no model content. */
export type HubAgent = {
  sessionId: string;
  parentSessionId?: string;
  runId?: string;
  role: string;
  agent?: string;
  model?: string;
  state: string;
  live: boolean;
  boundary: HubBoundary;
  currentTool?: HubCurrentTool;
  startedAt?: string;
  spend?: HubSpend;
  debug?: HubDebugSession[];
  eval?: HubEvalKernel[];
  jobs?: HubJob[];
  holdings?: HubTaskLease[];
  revision: number;
  retryOf?: string;
  paused?: HubPause;
};

/** Core's whole observable state of one root: the agent tree, the task DAG and the event cursor. */
export type HubView = {
  root: string;
  generatedAt: string;
  cursor: number;
  agents: HubAgent[];
  tasks: HubTask[];
  leases?: HubTaskLease[];
};

/** The payload of the verbs that take one; unused fields are ignored per verb. */
export type HubCommandArgs = {
  input?: string;
  agent?: string;
  policy?: string;
  maxSteps?: number;
  text?: string;
  unit?: string;
  target?: string;
  note?: string;
};
export type HubVerb = "start" | "pause" | "resume" | "step" | "cancel" | "retry" | "steer" | "handoff" | "attach" | "detach";
/**
 * One Hub command. `commandId` makes the call idempotent (the same id returns the first result, never a
 * second effect) and `expectedRevision` must be the revision of the view the action was formed against.
 */
export type HubCommand = {
  sessionId: string;
  runId?: string;
  commandId: string;
  expectedRevision: number;
  verb: HubVerb;
  args?: HubCommandArgs;
};

/**
 * A refused command is an outcome, not a bridge failure: the run is unchanged. `pending` (the id's first
 * execution has no recorded outcome yet) and `unrecorded` (the command ran; Core could not journal its
 * outcome) are outcomes too: the command must not be sent again, the view says what it did.
 */
export type HubOutcomeCode = "stale_revision" | "run_inactive" | "run_held" | "worktree_owned" | "rejected" | "invalid" | "duplicate" | "pending" | "unrecorded";
export type HubCommandOutcome = {
  status: "accepted" | "rejected" | "duplicate" | "pending" | string;
  verb: string;
  commandId: string;
  code?: HubOutcomeCode | string;
  error?: string;
  note?: string;
  target?: string;
  duplicate?: boolean;
  agent: HubAgent;
  expectedRevision: number;
  revision: number;
};

/** Live deliveries a full buffer dropped: the durable cursor range the panel read again. */
export type HubEventGap = { from: number; to: number; lost: number };
/**
 * One Hub stream delivery. `closed` marks the stream's last notice: it ended without the panel stopping it,
 * for the reason in `error`, and `cursor` is the last event it delivered.
 */
export type HubEventNotice = {
  sessionId: string;
  events: RuntimeEvent[];
  cursor: number;
  gap?: HubEventGap;
  repaired?: boolean;
  closed?: boolean;
  error?: string;
};

/** One worker message; delivery is Core's push state (queued -> delivered -> acked). */
export type WorkerMessage = {
  seq: number;
  rootId: string;
  senderId: string;
  recipientId: string;
  id: string;
  body?: string;
  createdAt: string;
  receivedAt?: string;
  withdrawn?: boolean;
  delivery?: "queued" | "delivered" | "acked" | string;
  deliveredSeq?: number;
  deliveredRun?: string;
  deliveredAt?: string;
  ackedAt?: string;
  attempts?: number;
};
export type WorkerMessagePage = { messages: WorkerMessage[]; cursor: number; hasMore: boolean };
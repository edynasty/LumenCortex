import type { HostEvent } from "../types";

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
  withheld?: boolean;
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
export type HubJob = { jobId: string; runId?: string; source?: string; state: string; command?: string; exitCode?: number; error?: string };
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
  pausedAt?: string;
  jobsState?: string;
  debugState?: string;
  evalState?: string;
};

/** Core's whole observable state of one root: the agent tree, the task DAG and the event cursor. */
export type HubView = {
  root: string;
  generatedAt: string;
  eventCursor: { state: string; cursor?: string };
  agents: HubAgent[];
  tasks: HubTask[];
  leases?: HubTaskLease[];
  leasesState?: string;
  incomplete?: boolean;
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
export type HubOutcomeCode = "stale_revision" | "run_inactive" | "run_held" | "worktree_owned" | "retry_in_thread" | "rejected" | "invalid" | "duplicate" | "pending" | "unrecorded";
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

/** Live deliveries the stream lost; the stream read the history it missed. */
export type HubEventGap = { lost: number };
/** Why a Hub stream ended without the panel stopping it. */
export type HubStreamEnd = "resync" | "cursor_reset" | "revoked" | "closed" | "failed" | string;
/**
 * One Hub stream delivery through the Host. `events` are processed events in history order, or one live
 * event. `cursor` is the backend's processed position, opaque; it is not proof that the page applied
 * anything (`useHubStream` keeps the applied cursor). `stream` is the StartHubEvents call that sent it and
 * `seq` numbers that stream's notices from 1. `opened` is the first notice: the panel re-reads Core's view
 * once to cover what happened before it. `refresh` asks for the same re-read. `closed` marks the last
 * notice, for `end` with the Host's message in `error`; `reset` says no cursor of this stream may be
 * resumed (the panel rebuilds from Core's view and starts at the end).
 */
export type HubEventNotice = {
  sessionId: string;
  stream: number;
  seq: number;
  events: HostEvent[];
  cursor?: string;
  opened?: boolean;
  gap?: HubEventGap;
  repaired?: boolean;
  refresh?: boolean;
  closed?: boolean;
  end?: HubStreamEnd;
  reset?: boolean;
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
export type WorkerMessagePage = { messages: WorkerMessage[]; cursor?: string; hasMore: boolean };
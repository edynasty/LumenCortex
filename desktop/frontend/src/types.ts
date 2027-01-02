/** Global config and workspace policy have independent compare-and-swap tokens. */
export type ToolPermissions = {
  scope?: "global" | "workspace";
  attachmentId?: string;
  globalDigest?: string;
  globalDisabled?: string[];
  disabled: string[];
  /** Compare-and-swap token: a save carries the revision it was based on. */
  revision: number;
  /** The retired Desktop file changed after Core imported it; saves and Starts are refused until reconciled. */
  legacyChanged?: boolean;
};

export type SkillScope = "global" | "project" | "effective";

/** The directory convention a skill was found in (Core's skills.Source* constants). */
export type SkillSource = "lumencortex" | "agents" | "claude" | "omp";

/** One skill Core discovered (ADR-0015). `readOnly` is a foreign root or a linked directory. */
export type Skill = {
  id: string;
  name: string;
  description?: string;
  scope: "global" | "project";
  source: SkillSource;
  basis: string;
  linked: boolean;
  readOnly: boolean;
  enabled: boolean;
  overridden: boolean;
  shadowedBy?: string;
  bytes?: number;
  error?: string;
};

export type SkillContentIdentity = {
  catalogScope: SkillScope;
  skillScope: Skill["scope"];
  source: SkillSource;
  id: string;
  basis: string;
};

export type MCPProtocolMode = "legacy" | "modern";
export type MCPConfigScope = "global" | "project" | "effective";
/** global | project — the file an entry is defined in (never "effective"). */
export type MCPDefinedScope = Exclude<MCPConfigScope, "effective">;

/** The permission an MCP tool is exposed with. A server's readOnlyHint makes its tools read; an
 *  override in the server entry can only be read, write or exec. */
export type MCPToolPermission = "read" | "write" | "exec";
/** Whether the server's annotation or the user's override decided the permission. */
export type MCPToolPermissionSource = "annotation" | "override";

export type MCPConfig = {
  id: string;
  name?: string;
  command: string;
  args?: string[];
  workspace?: string;
  protocolMode?: MCPProtocolMode;
  disabled?: boolean;
  /** Per-tool permission overrides, keyed by the tool name the server reports (ADR-0013). */
  tools?: Record<string, { permission?: MCPToolPermission }>;
  /** Where the entry is defined; set by Core on a listing, never saved. */
  scope?: MCPDefinedScope;
  /** Set by Core on a listing: the entry belongs to the project file of an untrusted workspace. */
  blockedByTrust?: boolean;
};

export type MCPStatus = {
  id: string;
  name?: string;
  command?: string;
  workspace?: string;
  protocolMode: MCPProtocolMode;
  protocolVersion?: string;
  running: boolean;
  pid?: number;
  pendingRequests: number;
  tools: number;
  lastError?: string;
  /** The file the running configuration came from. */
  scope?: MCPDefinedScope;
  /** The process belongs to the project file of an untrusted workspace: it keeps running, but its
   *  tools are not exposed to any run (ADR-0013). */
  blockedByTrust?: boolean;
};

export type MCPAgentTool = {
  name: string;
  description?: string;
  inputSchema: Record<string, unknown>;
  serverId: string;
  toolName: string;
  readOnly: boolean;
  /** The effective permission Core exposes the tool with; readOnly is permission === "read". */
  permission: MCPToolPermission;
  permissionSource?: MCPToolPermissionSource;
  scope?: MCPDefinedScope;
  toolSource?: "live" | "cache";
};

export type LSPPosition = {
  line: number;
  character: number;
};

export type LSPRange = {
  start: LSPPosition;
  end: LSPPosition;
};

export type LSPDiagnostic = {
  range: LSPRange;
  severity?: number;
  code?: unknown;
  source?: string;
  message: string;
};

// DESK-W3 LSP
export type LSPDiagnosticsState = "not-running" | "not-published" | "stale" | "clean" | "published";

export type LSPDiagnosticsResult = {
  state: LSPDiagnosticsState;
  language?: string;
  revision?: string;
  publishedRevision?: string;
  stale?: boolean;
  omitted?: boolean;
  complete: boolean;
  nextCursor?: string;
  diagnostics: LSPDiagnostic[];
};

export type LSPConfig = {
  name?: string;
  command: string;
  args?: string[];
  languageId?: string;
  workspace?: string;
};

// LSPStatus is the one server a host's explicit start (StartLSP) reports.
export type LSPStatus = {
  running: boolean;
  name?: string;
  command?: string;
  pid?: number;
  pendingRequests: number;
  diagnostics: number;
  lastError?: string;
};

// LSPServerStatus is one language server of the workspace's catalogue (GetLSPStatus lists them all).
// Core starts a server on demand, so a listed server reads "stopped" until an lsp_* call or a start
// wakes it; "idle" is a live process with no request in flight, "running" one handling a request,
// "unavailable" one whose command is not on PATH. Timestamps are RFC 3339 strings.
export type LSPServerStatus = {
  language: string;
  name?: string;
  command?: string;
  root: string;
  state: string;
  pid?: number;
  startedAt?: string;
  lastUsedAt?: string;
  lastError?: string;
};

export type Budget = {
  softBytes: number;
  hardBytes: number;
  maxAgents: number;
};

export type Usage = {
  promptTokens?: number;
  completionTokens?: number;
  totalTokens?: number;
  requests?: number;
};

/** Core's stored usage tally of a session (Host session row). A missing field is not observed; a 0 is a recorded 0. */
export type SessionUsage = Usage & {
  completeInputs?: number;
  completeOutputs?: number;
  reportedTotals?: number;
};

export type UpdateAction = "check" | "download" | "cancel" | "install" | "confirm";

/** A full Desktop snapshot, shared by the initial read, command receipts and desktop:update. */
export type UpdateState = {
  revision: number;
  phase: "idle" | "checking" | "available" | "downloading" | "verifying" | "ready" | "draining" | "applying" | "error";
  currentVersion: string;
  version?: string;
  notes?: string;
  downloaded?: number;
  total?: number;
  active?: number;
  needsConfirmation?: boolean;
  refreshWorkspace?: boolean;
  checked?: boolean;
  error?: string;
};

// BuildInfo is what GetBuildInfo reports: the versions compiled into this binary (version.go).
// The app version is the Desktop release (wails.json), not Core's runtime version.
export type BuildInfo = {
  app: string;
  appVersion: string;
  commit: string;
  commitSource: string;
  coreModule: string;
  coreVersion: string;
  coreLocal: boolean;
  coreLocalPath?: string;
  coreRuntimeVersion: string;
  goVersion: string;
  goos: string;
  goarch: string;
  builtAt?: string;
};

export type Health = {
  database: { kind: "workspace_store" | "unavailable" };
  budget: Budget;
  usedBytes: number;
  activeAgents: number;
  pressure: boolean;
};

export type RuntimeKind = "local" | "worktree";

/**
 * A session's runtime as the page shows it. `kind` "unknown" is a row that records no binding: it is not
 * local. A worktree's physical path is not projected by the Host.
 */
export type SessionRuntimeView = {
  kind: RuntimeKind | "unknown";
  path?: string;
  checkoutIdentity?: string;
  owner?: string;
  branch?: string;
  base?: string;
  head?: string;
};

/** Core's GetSessionRuntime answer: the checkout a session runs in. */
export type SessionRuntime = {
  kind: RuntimeKind;
  path: string;
  branch?: string;
  base?: string;
  head?: string;
  /** The session that created the worktree (Core's owner); a read-only subagent borrows it. */
  owner?: string;
  provisioning?: boolean;
};

export type RuntimeOwner = {
  sessionId?: string;
  kind: RuntimeKind;
  path: string;
  branch?: string;
};

export type WorktreeConflict = {
  path: string;
  owners: RuntimeOwner[];
};

export type WorktreeConflictReport = {
  conflicts: WorktreeConflict[];
  incomplete: boolean;
};

export type WorktreeHandoffPlan = {
  sessionId: string;
  runtime: SessionRuntime;
  targetBranch?: string;
  targetHead?: string;
  sourceHead?: string;
  commits: string[];
  sourceFiles: string[];
  targetFiles: string[];
  overlappingFiles: string[];
  sourceDirty: boolean;
  targetDirty: boolean;
  canApply: boolean;
  blockedReason?: string;
};

export type DeliveryAccess = {
  workspaceId: string;
  commandNamespace: string;
  version: string;
  pending: boolean;
  apply: boolean;
  resolveApply: boolean;
  holds: boolean;
  resolveHold: boolean;
  hub: boolean;
  respawn: boolean;
  history: boolean;
};

export type WorktreeVerifyApplyRequest = {
  goalId: string;
  deliveryOid: string;
  targetBranch: string;
  expectedHead: string;
};

export type DispatchHoldQuery = {
  after: number;
  limit: number;
};

export type DispatchHoldResolution = {
  home: string;
  dispatchId: string;
  incarnation: string;
  checkoutId: string;
  expectedFence: number;
  digest: string;
  processTreeStopped: boolean;
  checkoutClean: boolean;
  externalSessionClosed: boolean;
};

export type HubRespawnDriftedRequest = {
  parentSessionId: string;
  taskId: string;
  childSessionId: string;
  workUnitId: string;
  expectedContractRev: number;
  expectedRevision: number;
};

export type DispatchHoldView = {
  home: string;
  dispatchId: string;
  incarnation: string;
  checkoutId: string;
  harness: string;
  state: string;
  fence: number;
  untilMs: number;
  digest: string;
  executorUnconfirmed: boolean;
  effectUnconfirmed: boolean;
};

export type DispatchHoldPage = {
  items: DispatchHoldView[];
  nextCursor?: number;
};

export type DispatchHoldReceipt = {
  home: string;
  dispatchId: string;
  fence: number;
  state: string;
  proofDigest: string;
};

export type WorktreeApplyResolution = {
  namespace: string;
  commandId: string;
  expectedState: "partial" | "outcome_unknown";
  proofDigest: string;
};

/** Only applied confirms a checkout update. Partial and unknown require manual resolution. */
export type WorktreesVerifyApplyView = {
  namespace?: string;
  commandId?: string;
  state: "applied" | "unchanged" | "partial" | "outcome_unknown" | "resolved";
  reason?: string;
  deliveryOid: string;
  proofDigest: string;
};

export type WorktreeApplyResult = {
  plan: WorktreeHandoffPlan;
  action: GitActionResult;
  targetHead: string;
};

// Core's view of what a worktree cleanup would act on (ADR-0005). role is "" for a
// session without a worktree.
export type WorktreeRole = "" | "owner" | "borrower" | "uncertain";

export type WorktreeInspection = {
  sessionId: string;
  runtimeKind?: RuntimeKind;
  role?: WorktreeRole;
  owner?: string;
  path?: string;
  checkoutIdentity?: string;
  incomplete?: boolean;
  branch?: string;
  exists: boolean;
  registered: boolean;
  branchExists: boolean;
  head?: string;
  targetHead?: string;
  dirtyFiles?: string[];
  ignoredFiles?: string[];
  ignoredTruncated?: boolean;
  statusDigest?: string;
  unappliedCommits?: string[];
  uncertain?: string;
  /** Desktop's canonical workspace root, generation, and immutable token stamped by InspectSessionWorktree (R3-SOL-07). */
  workspace?: string;
  workspaceGeneration?: number;
  inspectionToken?: string;
  removeInspectionToken?: string;
};

// The default cleanup is {}. keepBranch and discard widen it; Core re-validates a
// discard against the head and digest the user reviewed. Expected* fields bind the
// destructive action to the inspected workspace, generation, checkout, operation, and token (R3-SOL-07).
// Desktop requires the inspected identity, HEAD and status digest before dispatching cleanup of an
// existing owner checkout. Core compares that witness again under its cleanup lease.
export type WorktreeCleanup = {
  keepBranch?: boolean;
  discard?: { expectHead: string; expectStatusDigest: string };
  expectedWorkspace?: string;
  expectedWorkspaceGeneration?: number;
  expectedCheckoutIdentity?: string;
  expectedOperation?: "delete" | "remove";
  inspectionToken?: string;
  expectedHead?: string;
  expectedStatusDigest?: string;
};

export type WorktreeCleanupResult = {
  action: "none" | "unbound" | "retained" | "removed";
  path?: string;
  branch?: string;
  directoryRemoved?: boolean;
  branchDeleted?: boolean;
  branchKept?: boolean;
  discarded?: boolean;
  commits?: string[];
  ignoredFiles?: string[];
};

export type SessionDependent = {
  sessionId: string;
  kind: string;
  reason: "running" | "owns_worktree" | "uncertain_worktree" | "independent";
};

export type WorktreeRefusalCode =
  | "dirty"
  | "unapplied"
  | "ignored"
  | "ownership"
  | "borrowed"
  | "stale"
  | "busy"
  | "runHeld"
  | "dependents"
  | "worktree_registration_pending"
  | "worktree_auto_move_unsupported"
  // The Host's generic refusal of a deletion: Core does not say why (a dependent session, a changed
  // worktree, a running job ...), and sends no inspection.
  | "refused";

export type WorktreeRefusal = {
  code: WorktreeRefusalCode;
  message: string;
  inspection?: WorktreeInspection;
  dependents?: SessionDependent[];
};

export type WorktreeCleanupOutcome = { result?: WorktreeCleanupResult; refusal?: WorktreeRefusal };

export type DeleteSessionOutcome = {
  result?: { sessionId: string; worktree: WorktreeCleanupResult; deletedChildren?: string[] };
  refusal?: WorktreeRefusal;
};

/** A validated entry from the Host's workspace-scoped membership snapshot. */
export type SessionMembershipEntry = { sessionId: string } & (
  | { status: "present"; resourceRevision: string }
  | { status: "absent" | "fenced" | "unknown"; resourceRevision?: never }
);

export type RecoveryCommandRef = { commandNamespace: string; commandId: string };
export type RecoverySubject = {
  scope: { workspaceId: string; sessionId: string };
  parentId: string;
  runId: string;
  runEpoch: string;
  subjectRevision: string;
};
export type RecoveryPlanEntry = {
  childId: string;
  kind?: string;
  status?: string;
  subject?: RecoverySubject;
  reason: string;
  faultRecoveriesRemaining?: number;
  withdrawn?: boolean;
  /** The last checkout state Core recorded for the subject's run; never sent as confirmWorktreeDigest. */
  worktreeDigest?: string;
};
export type RecoveryCurrentEffect = {
  executionId: string;
  latestInspectionId: string | null;
  latestReviewId: string | null;
  latestDisposition?: string;
  reviewSatisfied: boolean;
};
export type RecoveryEffect = {
  executionId: string;
  sourceRunId?: string;
  tool: string;
  argsDigest: string;
  hasPreState: boolean;
  current: RecoveryCurrentEffect;
};
export type RecoveryObservation = {
  recordId: string;
  kind: string;
  executionId: string;
  sourceRunId?: string;
  observation: string;
  decision: string;
  reason: string;
  inspectorVersion: number;
  evidenceDigest: string;
  createdAt: string;
  inspectionId?: string;
  disposition?: string;
};
export type RecoveryReadObservation = { requestId: string; toolCallDigest: string; observation: string; reason: string };
export type RecoveryDecision = {
  state: string;
  inspection?: RecoveryObservation;
  grant?: { authorization: RecoveryCommandRef; state: string };
  recovery?: { action: string; resultSessionId: string; resultRunId?: string; resultEpoch?: string; faultDebit: boolean; stage: string };
};
export type RecoveryWriteVerb = "inspect" | "review" | "reconcile" | "authorize" | "recover";
export type RecoveryCapabilities = {
  transport: string;
  /** The namespace the daemon issued this connection; every recovery write's command ref carries it. */
  commandNamespace?: string;
} & Record<RecoveryWriteVerb, {
  name: string;
  supported: boolean;
  available: boolean;
  permitted: boolean;
  reason?: string;
}>;
export type RecoveryCommandResult<T> = { result: T; receipt: { commandNamespace: string; commandId: string; phase: string; outcome?: string; durability: string } | null };
export type RecoveryWriteRequest = RecoverySubject & { executionId?: string; inspectionId?: string; expectedEvidenceDigest?: string; expectedReviewId?: string | null; disposition?: string; action?: string; confirmWorktreeDigest?: string; authorization?: RecoveryCommandRef };

// Core runtime.SubagentNode. kind is the relation: "subagent" (read-only helper) or "execution"
// (an execution task in its own worktree, ADR-0006 D4). active: this process runs it.
export type SubagentNode = {
  sessionId: string;
  parentSessionId?: string;
  kind: "subagent" | "execution" | string;
  // Relation mode, e.g. "imported" for a historical OMP child session.
  mode?: string;
  // The catalog agent the child pinned (ADR-0009 A3); absent before its first Start.
  agent?: string;
  goal: string;
  status: string;
  active: boolean;
  createdAt?: string;
  updatedAt?: string;
  runtime?: Omit<SessionRuntime, "path"> & { path?: string; role?: string; provisioning?: boolean };
  modelRef?: string;
  runId?: string;
  usage?: Usage;
  withdrawn?: boolean;
  verification?: string;
  completion?: string;
  delivery?: { status: string; runId?: string; files?: { path: string; change: string }[]; missing?: string[]; issueClasses?: string[]; omitted?: boolean };
  review?: { passed: boolean; source?: string; at: string; findings?: string[]; findingsOmitted?: boolean };
  children?: SubagentNode[];
};

export type SubagentTreeView = { nodes: SubagentNode[]; incomplete: boolean };

export type SessionCheckpoint = {
  sessionId: string;
  seq: number;
  at: string;
  reason: string;
  json: unknown;
};

// The thread's start_task grant (ADR-0006 D4). Core stores it in the ui key and enforces the value
// passed at each Start; "none" is the default and is never stored.
export type Delegation = "none" | "propose" | "isolated";

export type SessionUIPatch = {
  title?: string;
  pinned?: boolean;
  archived?: boolean;
  delegation?: Delegation;
};

// Core runtime.ExecutionTask: a task Core started.
export type ExecutionTask = {
  sessionId: string;
  parentSessionId: string;
  taskId?: string;
  base: string;
  runtime: SessionRuntime;
  status: string;
};

// Core taskstate.Task: a task the thread proposed or started.
export type ThreadTask = {
  workUnitId?: string;
  id: string;
  objective: string;
  objectiveOmitted?: boolean;
  state: "proposed" | "started" | string;
  // The catalog agent the task runs (ADR-0009 A3); absent in tasks recorded before it.
  agent?: string;
  sessionId?: string;
  proposedAt?: string;
  startedAt?: string;
};

// Core runtime.TaskResult: the JSON of a task_result row, after its header line.
export type TaskResult = {
  taskId?: string;
  sessionId: string;
  agent?: string;
  objective: string;
  status: string;
  errorKind?: string;
  error?: string;
  final?: string;
  openUnits?: TaskResultUnit[];
  checks: TaskResultCheck[] | null;
  checksError?: string;
  handoff?: TaskHandoff;
  handoffError?: string;
};

export type TaskResultUnit = {
  id: string;
  goal: string;
  status: string;
};

export type TaskResultCheck = {
  id: string;
  required: boolean;
  satisfied: boolean;
  status: string;
  provenance?: string;
};

export type TaskHandoff = {
  branch: string;
  path: string;
  base?: string;
  head?: string;
  exists: boolean;
  dirtyFiles?: string[];
  dirtyCount: number;
  unappliedCommits: number;
};

/**
 * A session as Core's Host session row describes it (session.rows.list / session.rows.get, Host API 1.2).
 * It carries no raw metadata, error text or usage blob: `cause` is a known category, `runtime` the recorded
 * binding without a checkout path (read through GetSessionRuntime), and a missing field is unknown.
 */
export type Session = {
  id: string;
  /** The executor is fixed at creation; older rows are native. */
  harness?: string;
  createdAt: string;
  updatedAt: string;
  status: string;
  /** "thread" for a top-level session, "child" for a subagent or execution child. */
  kind?: string;
  provider?: string;
  model?: string;
  modelRef?: string;
  // The catalog agent the session is pinned to (ADR-0009), empty before its first Start.
  agent?: string;
  goal: string;
  final?: string;
  title?: string;
  pinned?: boolean;
  archived?: boolean;
  /** The thread's stored start_task preference, not a grant; a child's is "none". */
  delegation?: string;
  parentSessionId?: string;
  childMode?: string;
  cause?: { kind: string; at?: string };
  runtime?: { kind: string; branch?: string };
  usage?: SessionUsage;
  /** Set only by CreateSessionWithRuntime when Core persisted the session but AttachWorktree failed (SR-06). */
  worktreeError?: string;
};

/** One page of session rows, newest first; `nextPageToken` continues it, absent at the end. */
export type SessionPage = {
  sessions: Session[];
  nextPageToken?: string;
};

/** A run the Host observes. Its end is reported by the session's status and events, not by this entry. */
export type ActiveRun = {
  sessionId: string;
  runId: string;
  sessionEpoch: string;
  cancelRequested?: boolean;
};

/**
 * A Start the Host admitted (`phase` "admitted" or "settled"), or the Debug pre-dispatch ("embedded").
 * `session` is the row read after it; when that read failed it is absent and `readError` says why. The run
 * was started either way.
 */
export type StartOutcome = {
  sessionId: string;
  runId?: string;
  phase: string;
  outcome?: string;
  settlement?: string;
  session?: Session;
  readError?: string;
};

/** A presentation write Core accepted; `session` is the row read after it, absent when that read failed. */
export type SessionPresentationResult = {
  sessionId: string;
  written: boolean;
  session?: Session;
  readError?: string;
};

export type WorkflowGateSummary = {
  id: string;
  type: string;
  title: string;
  description: string;
};

export type WorkflowSummary = {
  id: string;
  title: string;
  currentAction: string;
  currentTitle: string;
  terminal: boolean;
  status: string;
  allowedTools?: string[];
  canFinish: boolean;
  pendingGates: WorkflowGateSummary[];
  /**
   * The approval basis the summary was read at (Core's Task State revision and run identity). Opaque:
   * an approval hands it back unchanged, and Core refuses it when the state changed since.
   */
  revision: string;
  runId?: string;
  runEpoch?: string;
};

/**
 * The open project read through the Host: Core's canonical path, the first page of session rows
 * (`sessionsMore` when Core has more) and the observed runs. Storage health is read separately (GetHealth).
 */
export type WorkspaceState = {
  workspace: string;
  workspaceGeneration?: number;
  sessions: Session[];
  sessionsMore?: boolean;
  activeRuns: ActiveRun[];
  activeRunsTruncated?: boolean;
  hostApi?: string;
  schedulerActivationUnknown?: boolean;
};

/** One project of the window's list as Desktop last read it (backend.ProjectState). */
export type ProjectState = {
  /** The project as the window named it; `state.workspace` is Core's canonical path. */
  path: string;
  state: WorkspaceState;
  /** The step each active run is on, by session. A run that is writing text has none. */
  doing?: Record<string, RunStep>;
  /** The approval each stopped thread waits for, by session. */
  gates?: Record<string, PendingGate>;
  /** Threads whose run ended while the window did not show them. */
  unseen?: string[];
  /** Why the project could not be read; `state` then holds nothing. */
  error?: string;
};

/** The last tool call a run started: the tool and what it acts on, as Core masks it. */
export type RunStep = { tool: string; target?: string };

/** The first approval a thread waits for, and how many more wait behind it (backend.PendingGate). */
export type PendingGate = { id: string; title: string; more?: number };

/** An approval that stands; `startError` says why the run did not go on after it (backend.GateApproval). */
export type GateApproval = { started: boolean; startError?: string };

/** The native island's settings and words (IslandConfig in island.go). */
export type IslandConfig = {
  enabled: boolean;
  display: "front" | "main" | "pointer";
  labels: Record<
    | "running" | "waiting" | "needs" | "done" | "failed" | "stopped" | "writing" | "approve" | "approving" | "view" | "approveFailed"
    | "continueFailed" | "noProject" | "runningCount" | "waitingCount" | "endedCount" | "more" | "now" | "minutes" | "hours"
    | "empty" | "emptyHint" | "newChat" | "openApp" | "updateBadge" | "updateTitle" | "updateHint" | "idle",
    string
  >;
  verbs: Record<string, string>;
  causes: Record<string, string>;
  run: AgentConfig;
};

/** A change of a live answer (backend.ReplyNotice). */
export type ReplyNotice = {
  sessionId: string;
  kind: "open" | "append" | "reset" | "stored" | "closed";
  /** Names the answer: a retry and the next step are new ones. */
  attempt?: number;
  text?: string;
  thought?: string;
  /** The live copy reached its bound; the stored row has the rest. */
  truncated?: boolean;
  /** The tool call the model is writing and how much of its arguments arrived. */
  tool?: string;
  toolBytes?: number;
  seq?: number;
};

export type RuntimeEvent = {
  /** Runtime owner stamped before the Desktop event enters the Wails queue. */
  workspaceGeneration?: number;
  id?: string;
  schemaVersion?: number;
  runId?: string;
  parentRunId?: string;
  workerId?: string;
  taskId?: string;
  sequence?: number;
  cursor?: number;
  phase?: string;
  correlationId?: string;
  causationId?: string;
  sensitivity?: string;
  reliability?: "live" | "durable" | "unavailable";
  seq: number;
  at: string;
  type: string;
  sessionId?: string;
  data?: Record<string, unknown>;
};

/**
 * One event as the Host delivers it (events.history, the Hub stream). `cursor` is opaque: it is only ever
 * handed back to the Host. `data` is absent with its size when the Host left it out for its size.
 */
export type HostEvent = {
  id: string;
  type: string;
  schemaVersion: number;
  reliability: "live" | "durable" | "unavailable" | string;
  sessionId?: string;
  runId?: string;
  workerId?: string;
  taskId?: string;
  phase?: string;
  at: string;
  cursor?: string;
  data?: Record<string, unknown>;
  dataBytes?: number;
  dataOmitted?: boolean;
};
/**
 * One page of durable history through the Host. `reset` is the Host's reason the cursor cannot be
 * resumed; the page is then empty and the reader starts again from the beginning.
 */
export type HostEventsPage = { events: HostEvent[]; nextCursor?: string; prunedThrough?: string; hasMore: boolean; reset?: string };

export type RuntimeEventSearchQuery = { sessionId: string; search: string; type?: string; after: string; limit?: number };
export type RuntimeEventSearchPage = {
  events: HostEvent[]; cursor: string; highWatermark: string; prunedThrough: string; hasMore: boolean; reset?: string;
};
type HostSessionScope = { workspaceId: string; sessionId: string };
type ContextTokenCount = { quality: "exact" | "estimated" | "unknown"; tokens: number | null };

/** The most recent answered main request, not the live prompt or host memory. */
export type SessionContextWindow = {
  scope: HostSessionScope;
  capturedAt: string;
  observationId: string;
  sampleStatus: string;
  step?: string;
  answeredSeq?: string;
  answeredAt?: string;
  projectionMode: string;
  modelContextLimit: ContextTokenCount;
  limitSource: string;
  outputReserve: ContextTokenCount;
  effectiveMargin: ContextTokenCount;
  usableLimit: ContextTokenCount;
  used: ContextTokenCount;
  segments: (ContextTokenCount & { kind: "system" | "state" | "tools" | "history" })[];
  occupancy?: number;
  droppedGroups?: string;
  firstIncludedSeq?: string;
  windowStartSeq?: string;
  lastReset: { sequence: string; at?: string } | null;
  lastCompaction: { sequence: string; at?: string } | null;
  sampleRelation: string;
};

/** Read-only verification against current evidence. `null` is not a negative verdict. */
export type SessionVerification = {
  scope: HostSessionScope;
  recordStatus: string;
  updatedAt?: string;
  freshness: string;
  claims: { required: number; confirmed: number; stale: number; unsettled: number; rejected: number; complete: boolean };
  verifiedNow: boolean | null;
};
/**
 * Core's answer to a subtree Stop, by target state (backend.StopOutcome). `requested` is a request, not
 * a confirmation: a run has stopped when Core's state says so. `elsewhere` runs in another process;
 * `changed` changed generation, was not admitted yet or was left out; `unknown` is a state this build does
 * not know. `truncated`: Core listed only the first runs, and the others were not asked to stop.
 */
export type StopOutcome = { requested: string[]; elsewhere: string[]; changed: string[]; unknown: string[]; truncated: boolean };
// One stored event's detail through the Host (events.detail). An argument or result over the Host's
// detail bound is left out with its size (contentOmitted); "unavailable" is a status Core did not name.
export type RuntimeEventDetails = {
  contentStatus: "metadata_only" | "bounded_transcript" | "withheld" | "unavailable" | string;
  arguments?: unknown;
  result?: unknown;
  argumentsBytes?: number;
  resultBytes?: number;
  contentOmitted?: boolean;
};
export type AgentDebugBreakpoint = { id: string; event: string; enabled: boolean; once?: boolean; tool?: string; agent?: string; conditions?: Record<string, string> };
export type AgentDebugSnapshot = {
  runId: string;
  state: string;
  revision: number;
  boundary: { event: string; step: number; tool?: string; toolCallId?: string; agent?: string; failed?: boolean; denied?: boolean };
  breakpoints: AgentDebugBreakpoint[];
  reason?: string;
  /** The daemon session's snapshot does not report the run's breakpoints (DESK-W3 C29). */
  breakpointsUnknown?: boolean;
};
/** One bounded debug.agent.watch read (DESK-W3); `unavailable` in the Embedded session, which has no watch. */
export type AgentDebugWatchBatch = { items: Array<{ kind: string; sequence: string; snapshot: AgentDebugSnapshot }>; unavailable?: boolean };
export type AgentDebugCommand = { sessionId: string; runId: string; revision: number; action: string; breakpoints?: AgentDebugBreakpoint[] };

export type Message = {
  sessionId: string;
  seq: number;
  role: string;
  /** Null for a row the Host does not carry because it exceeds its message bound (`contentOmitted`). */
  json: unknown;
  /** Read-only history detail, separate from the answer and tool payload. */
  displayThought?: string;
  /** A row no run sends again (revoked source, privacy); still shown. */
  withheld?: boolean;
  contentOmitted?: boolean;
  /** The size of an omitted row. */
  contentBytes?: number;
};

export type MessagePage = {
  messages: Message[];
  hasMore: boolean;
  nextBefore: number;
};



/** Why a provider gave no model list (Core ProviderProbeReason); it never carries the provider's text. */
export type ProviderProbeFailure = {
  reason: "credential_missing" | "unauthorized" | "upstream_status" | "timeout" | "unreachable" | "invalid_response";
  httpStatus?: number;
};

export type ProviderConnectionResult = {
  ok: boolean;
  modelCount: number;
  failure?: ProviderProbeFailure;
};

export type ProviderModelsResult = {
  models: string[];
  truncated?: boolean;
  failure?: ProviderProbeFailure;
};

export type ProviderPackage = "openai-compatible" | "openai-responses" | "anthropic-messages";

// Per-provider credential state from the backend. `ref` is the configured reference
// ({env:NAME} / {secret:NAME}) — never a secret value.
export type CredentialStatus = {
  providerId: string;
  scope: ProviderCatalogScope;
  source: "none" | "env" | "stored";
  ref?: string;
  set: boolean;
};

export type ProviderModel = {
  serviceTier?: string;
  promptCache?: string;
  name?: string;
  modelID?: string;
  limit?: { context?: number; output?: number };
  // How effort is encoded for this model and which levels it accepts. reasoning.echo stays in the
  // file: it is outside this DTO. `format` "" means the provider package's default.
  reasoning?: { format?: string; efforts?: string[] };
  // Set only when saving a rename: the key this model had in the file that was read.
  renamedFrom?: string;
};

export type ProviderDefinition = {
  name?: string;
  package?: ProviderPackage;
  settings?: {
    serviceTier?: string;
    promptCache?: string;
    baseURL?: string;
    endpoint?: string;
    apiKey?: string;
  };
  models?: Record<string, ProviderModel>;
  // Set only when saving a rename: the id this provider had in the file that was read.
  renamedFrom?: string;
};

export type RoleChain = string | string[];

export type ProviderCatalog = {
  $schema?: string;
  model?: string;
  roles?: Record<string, RoleChain>;
  providers: Record<string, ProviderDefinition>;
};

export type ProviderCatalogScope = "global" | "workspace";

// One configuration file as the provider panel edits it. `digest` is the identity the file had
// when it was read; saving sends it back, and a changed file is rejected as a conflict.
export type ProviderCatalogDocument = {
  scope: ProviderCatalogScope;
  path: string;
  digest: string;
  catalog: ProviderCatalog;
};

// A catalog model as Core resolves it. It carries no credential and no header.
export type ModelInfo = {
  ref: string;
  providerName: string;
  modelName: string;
  modelID: string;
  context: number;
  output: number;
  toolCalling: boolean;
  inputModalities: string[];
  reasoningFormat: string;
  efforts?: string[];
  serviceTier?: string;
  supportsFast?: boolean;
  apiKeyEnv?: string;
  apiKeySet: boolean;
};

// Core's structured configuration warning; `message` is shown for a code this build does not know.
export type ConfigWarning = {
  code: string;
  path?: string;
  key?: string;
  moveTo?: string;
  trustEntry?: string;
  trustFile?: string;
  message: string;
};

export type ConfigState = {
  workspace: string;
  trusted: boolean;
  model: string;
  failover: string[];
  models: ModelInfo[];
  warnings: ConfigWarning[];
  globalPath: string;
  workspacePath?: string;
  globalDigest: string;
  workspaceDigest?: string;
  concurrency: ConcurrencyState;
};

// Core's global agent concurrency (ADR-0008), read at every run start.
export type AgentConcurrency = {
  maxAgents: number;
  maxChildrenPerParent: number;
};

// The effective limits with Core's defaults and schema bounds.
export type ConcurrencyState = {
  current: AgentConcurrency;
  default: AgentConcurrency;
  max: AgentConcurrency;
};

// A per-model reasoning level, or "auto" (Core classifies each turn and resolves one level; the
// heuristic applies when no effort.auto.model judge is configured).
// Core's effort ladder, lowest first, and per reasoning.format of one provider package the levels
// that format accepts (backend.ReasoningEffortChoices).
export type ReasoningEffortChoices = { levels: string[]; accepted: Record<string, string[]> };

export type AgentEffort = "none" | "minimal" | "low" | "medium" | "high" | "xhigh" | "max" | "auto";

export type HarnessDescriptor = { id: string; label: string; loginCommand?: string };
export type HarnessSetting = { id: string; value: string };
export type HarnessChoice = { value: string; name: string };
export type HarnessOption = {
  id: string; name: string; category?: string; currentValue: string; options?: HarnessChoice[] | null;
};
export type HarnessCatalogEntry = {
  harness: string;
  label: string;
  status: "registered" | HarnessView["status"];
  version?: string;
  updatedAt?: string;
  configOptions?: HarnessOption[] | null;
};
export type HarnessPermissionOption = { optionId: string; name: string; kind: string };
export type HarnessPermission = { id: string; title: string; options?: HarnessPermissionOption[] | null };
export type HarnessActivity = { id: string; kind: string; title?: string; status?: string; text?: string };
export type HarnessView = {
  harness: string;
  status: "ready" | "missing" | "auth_required" | "setup_required" | "untrusted" | "protocol_error"
    | "running" | "idle" | "failed" | "interrupted" | "completed" | "resume_unsupported" | "refusal" | "output_limit";
  version?: string;
  runId?: string;
  text?: string;
  thought?: string;
  configOptions?: HarnessOption[] | null;
  settings?: HarnessSetting[] | null;
  activities?: HarnessActivity[] | null;
  permission?: HarnessPermission | null;
};

export type AgentConfig = {
  harness?: string;
  harnessSettings?: HarnessSetting[];
  harnessPaths?: string[];
  modelRef?: string;
  // Native turn only. Omit to inherit, "priority" for Fast, "none" to turn it off.
  serviceTier?: string;
  effort?: AgentEffort;
  policy?: "read-only" | "workspace" | "full";
  maxSteps?: number;
  maxToolCallsPerStep?: number;
  toolDenylist?: string[];
  maxTokens?: number;
  temperature?: number;
  delegation?: Delegation;
  // The Core catalog agent the turn runs (ADR-0009). Empty keeps the session's pinned agent. The
  // agent's instructions and ceilings are Core's: the composer names an agent, never its text.
  agent?: string;
  debug?: { pauseOnStart?: boolean; breakpoints?: AgentDebugBreakpoint[] };
};

export type AgentUse = "conversation" | "delegation" | "both";
export type AgentPolicy = "read-only" | "workspace" | "full";
export type AgentDelegation = "none" | "propose" | "isolated";
export type AgentSource = "builtin" | "global" | "workspace" | "preset";

// One ordered model candidate: the agent's failover chain. `effort` is that candidate's own level.
export type AgentModelItem = {
  model: string;
  effort?: AgentEffort;
};

// One agent of Core's merged catalog. `models` null means the agent inherits a list. `source` is
// where the definition came from; a workspace definition is shown but edited in that file.
export type AgentEntry = {
  id: string;
  name: string;
  description?: string;
  use: AgentUse;
  policy: AgentPolicy;
  delegation: AgentDelegation;
  instructions: string;
  effort?: AgentEffort;
  role?: string;
  serviceTier?: string;
  firstModel?: string;
  models: AgentModelItem[] | null;
  builtin: boolean;
  markdown?: boolean;
  /** Saved effective state, including the definition's default. */
  disabled?: boolean;
  /** Global override; absent inherits the definition's enabled state. */
  enabled?: boolean;
  source: AgentSource;
  digest: string;
  forConversation: boolean;
  editable: boolean;
  // Set on a preset only: the oh-my-pi agent it derives from and the modelRoles key its models came
  // from. A saved agent has neither.
  origin?: string;
  ompRole?: string;
};

// Core's catalog bounds, so the page explains a refusal while typing; Core validates again.
export type AgentLimits = {
  maxCustom: number;
  name: number;
  description: number;
  instructions: number;
  models: number;
  idPattern: string;
};

// One piece of the prompt a run would send, with its provenance (Core's runtime.PromptLayer). Text
// is exactly what the layer contributes, and is empty when the layer is not included.
export type PromptLayer = {
  kind: string;
  source?: string;
  scope?: string;
  included: boolean;
  // Why the layer is not included: "missing", "untrusted workspace", "no enabled skills", ...
  reason?: string;
  bytes: number;
  text?: string;
  truncated?: boolean;
  warning?: string;
};

// One tool the run's step could offer (Core's runtime.PromptTool). Reason is the filter that
// withholds it: policy, allowlist, denylist or delegation.
export type PromptTool = {
  name: string;
  permission: string;
  source: string;
  included: boolean;
  reason?: string;
};

// What the effective-prompt tab asks for: the host's grant only. Core narrows it by the agent's
// ceilings, exactly as at a Start.
export type EffectivePromptRequest = {
  sessionId?: string;
  agent?: string;
  policy?: string;
  delegation?: string;
  interactive?: boolean;
};

// Core's description of the run's prompt. Desktop displays it; it never assembles one.
export type EffectivePrompt = {
  workspace: string;
  trusted: boolean;
  agent: string;
  policy: string;
  delegation: string;
  layers: PromptLayer[];
  tools: PromptTool[];
  warnings?: string[];
};

export type AgentCatalog = {
  roles?: string[];
  agents: AgentEntry[];
  limits: AgentLimits;
  globalPath: string;
  globalDigest: string;
};

// Task State (Core runtime.TaskStateInfo, ADR-0006). The host view already includes queued edits.
export type TaskReference = {
  id: string;
  kind?: "path" | "thread" | string;
  target?: string;
  note?: string;
  state?: "included" | "excluded" | "suggested" | string;
  by?: string;
  at?: string;
  targetWithheld?: boolean;
  noteOmitted?: boolean;
};

// A note the agent (note_write) or the user wrote (ADR-0010 D1). Cites are workspace paths with the
// git blob they had when the note was written; the Task pane shows them as written.
export type TaskNote = {
  id: string;
  text: string;
  by: "agent" | "user" | string;
  cites?: { path: string; blob?: string }[];
  at: string;
};

// The user adds a note (no id), rewrites one (id + text) or removes one (id + remove).
export type TaskNoteEdit = { id?: string; text?: string; remove?: boolean };

// One thread note as Core's read_thread reports it: the Task State note with each cite's freshness
// checked against the main checkout (ADR-0010 D4). Stale notes are flagged, never hidden; a missing
// `stale` means freshness is unknown.
export type ThreadNoteView = {
  id: string;
  by: "agent" | "user" | string;
  text: string;
  cites?: { path: string; stale?: boolean }[];
  stale?: boolean;
};

export type TaskResolutionState = "open" | "done" | "dropped";

export type TaskResolution = {
  state: TaskResolutionState | string;
  by?: "user" | "evidence" | "reopen" | string;
  actor?: string;
  at?: string;
  refs?: string[];
  cancelledUnits?: string[];
};

export type TaskObligation = "work_units" | "gate" | "workflow" | "pending_application" | "checks" | "tasks" | string;

export type TaskStateInfo = {
  sessionId: string;
  version: number;
  pendingEdits: number;
  state: {
    brief?: string;
    references?: TaskReference[];
    // Newest last, as Core stores them.
    notes?: TaskNote[];
    resolution?: TaskResolution;
    windowStartSeq?: number;
    // The execution tasks the thread proposed or started, oldest first.
    tasks?: ThreadTask[];
  };
  obligations: TaskObligation[] | null;
  readyForReview: boolean;
  evidenceError?: string;
  evidenceUnavailable?: boolean;
  stateUnavailable?: boolean;
  withdrawn?: boolean;
  briefOmitted?: boolean;
  tasksTruncated?: boolean;
  notesTruncated?: boolean;
  notificationsHasMore?: boolean;
  notificationsOmitted?: number;
};

export type TaskReferenceEdit = {
  kind: "path" | "thread";
  target: string;
  note?: string;
  state: "included" | "excluded" | "removed";
};

// Checks (design §4.7, M4.1): configured checks, results with provenance "runtime" or "human:<id>",
// and content-addressed artifacts. Core decides; the UI shows its view.
export type CheckSpec = {
  id: string;
  kind: "test" | "build" | "schema" | string;
  commandSummary?: string;
  files?: string[];
  required: boolean;
  source: "global" | "workspace" | string;
};

export type CheckResult = {
  seq?: number;
  workUnitId?: string;
  check: string;
  kind: string;
  status: "passed" | "failed" | "error" | string;
  provenance: string;
  fingerprint: string;
  artifacts: string[] | null;
  at: string;
};

export type CheckAcceptanceTarget = {
  specDigest: string;
  approvalEpoch: number;
  fingerprint: string;
  decisionRef?: string;
};

export type CheckInfo = {
  spec: CheckSpec;
  satisfied: boolean;
  deciding?: CheckResult;
  newest?: CheckResult;
  acceptance?: CheckAcceptanceTarget;
  refused?: string;
};

export type ChecksInfo = {
  sessionId: string;
  // head is "" outside git: no result is reused there and nothing can be accepted.
  env: { head: string; dirtyHash: string; truncated?: boolean };
  checks: CheckInfo[] | null;
  warningCodes?: string[];
  trustActionAllowed?: boolean;
};

export type CheckArtifact = {
  hash: string;
  kind: "log" | "diff" | string;
  size: number;
  truncated: boolean;
  text: string;
};

export type SearchMatch = {
  path: string;
  line: number;
  column?: number;
  text: string;
};

export type SearchResult = {
  matches: SearchMatch[];
  truncated: boolean;
  engine: string;
};

export type FileResult = {
  paths: string[];
  truncated: boolean;
};

/** One entry of a Core directory listing; path is workspace-relative with forward slashes. */
export type DirEntry = {
  name: string;
  path: string;
  kind: "dir" | "file" | "symlink";
  size?: number;
};

/** One level of the workspace tree; "" is the root and a listing is capped by Core. */
export type DirListing = {
  path: string;
  entries: DirEntry[];
  truncated: boolean;
};

/** One checkout file as Core read it for the editor (CORE-REQ-02). */
export type WorkspaceFile = {
  /** Checkout-relative, forward slashes. */
  path: string;
  /** The bytes on disk; the rev read_file and edit.committed name. */
  revision: string;
  size: number;
  /** Not UTF-8 text: content, bom and eol are empty. */
  binary: boolean;
  /** Without a leading BOM; line endings as on disk. */
  content: string;
  bom: boolean;
  eol: "lf" | "crlf" | "";
};

/** Why the Host would not read a file. `refused` does not distinguish withheld grants and protected paths. */
export type FileReadProblem = "not_found" | "too_large" | "not_regular" | "refused"
  | "worktree_missing" | "worktree_not_ready" | "worktree_unavailable";

/** The file, or the Host's reason for not reading it. Size is absent if not provided. */
export type FileRead = { file?: WorkspaceFile; problem?: FileReadProblem; size?: number };

export type GitFileStatus = {
  path: string;
  index: string;
  worktree: string;
};

export type GitHistory = {
  branches: { name: string; hash: string; current: boolean; remote: boolean }[];
  commits: { hash: string; parents: string[]; subject: string; author: string; timestamp: number }[];
  truncated: boolean;
};

export type GitCommitDetail = {
  hash: string;
  body: string;
  files: { path: string; status: string }[];
  truncated: boolean;
};

export type GitStatus = {
  files: GitFileStatus[];
  incomplete?: boolean;
};

export type GitDiff = {
  path?: string;
  content: string;
  bytes: number;
  truncated: boolean;
  staged: boolean;
};

export type GitActionResult = {
  output: string;
  truncated: boolean;
};

export type ShellResult = {
  command: string;
  exitCode: number;
  duration: number;
  stdout: { total: number; truncated: boolean };
  stderr: { total: number; truncated: boolean };
  cancelled: boolean;
};

// Session import and the plugin platform (Core runtime, ADR-0012). Core's plugins read another
// runtime's session files, preview what an import would write and import the visible history as
// native sessions; these are its wire types.

// One running session import source, e.g. "omp". A disabled or failed plugin has no source.
export type ImportSource = {
  id: string;
  name: string;
  // Version of the source's conversion rules, recorded with each imported session.
  converter: number;
  // The directory the source reads when the import names no root.
  defaultRoot?: string;
};

// Which sessions to list: Root "" is the source's default directory, All widens from this workspace
// to every workspace, Query filters by title, id or directory, Limit defaults to 100 (at most 500).
export type ImportListOptions = {
  root?: string;
  all?: boolean;
  query?: string;
  limit?: number;
};

// The native session a source session was imported into. SourceChanged means the source file
// differs from the bytes that were imported; the import is never re-applied.
export type ImportRef = {
  sessionId: string;
  importedAt: string;
  sourceChanged: boolean;
};

// One top-level session of a source as the import dialog lists it.
export type ImportSessionSummary = {
  source: string;
  path: string;
  id: string;
  title?: string;
  cwd: string;
  createdAt: string;
  updatedAt: string;
  size: number;
  children: number;
  // True when the session ran in this workspace or below it.
  workspaceMatch: boolean;
  imported?: ImportRef;
  // DESK-W3 Import: Core does not disclose source file paths or timestamps.
  redacted?: boolean;
  complete?: boolean;
  omitted?: boolean;
};

// What a conversion copied, changed and left out.
export type ImportStats = {
  rows: number;
  userMessages: number;
  assistantMessages: number;
  toolCalls: number;
  toolResults: number;
  notices: number;
  markers: number;
  thinkingBlocks: number;
  hiddenMessages: number;
  retriedTurns: number;
  images: number;
  compactions: number;
  branchReturns: number;
  interruptedCalls: number;
  orphanResults: number;
  duplicateCalls: number;
  truncatedRows: number;
};

// A preview finding: a stable code the UI localizes, and Core's English explanation.
export type ImportWarning = {
  code: string;
  message: string;
};

// One subagent session imported with its parent.
export type ImportChildPreview = {
  key: string;
  sessionId: string;
  agent?: string;
  goal: string;
  rows: number;
  aborted?: boolean;
};

export type ImportPreview = {
  source: ImportSessionSummary;
  // The native id the session gets (or got).
  sessionId: string;
  goal: string;
  model?: string;
  firstUser?: string;
  lastAssistant?: string;
  stats: ImportStats;
  offBranch: number;
  malformed: number;
  children?: ImportChildPreview[];
  childrenSkipped?: number;
  sha256: string;
  warnings?: ImportWarning[];
  // DESK-W3 Import: daemon previews contain no source message excerpts.
  redacted?: boolean;
};

// AlreadyImported means nothing was written: the session exists from an earlier import.
export type ImportResult = {
  sessionId: string;
  alreadyImported: boolean;
  sourceChanged: boolean;
  sessions: number;
  preview: ImportPreview;
};

// Plugins (ADR-0012). A plugin is an in-process extension Core starts and stops; the Settings →
// Plugins pane shows this catalog and flips a plugin's enablement. The catalog is the Host's
// redacted projection (plugins.catalog.inspect, DT04-CR-04): symbolic locations and closed codes,
// never a path or a raw error.

/** The lifecycle states this Desktop knows; a newer Core may report another (`PluginInfo.state`). */
export type PluginState = "registered" | "running" | "disabled" | "stopped" | "failed";

export type PluginManifest = {
  id: string;
  name: string;
  version: string;
  description?: string;
  apiVersion: number;
  capabilities: string[];
  // A short semantic icon name (e.g. "import"); Desktop maps it to a glyph and falls back to the
  // generic plugin icon for unknown or absent names.
  icon?: string;
};

/** The session import source a plugin registered: its id, name and converter, never its directory. */
export type PluginImportSource = {
  id: string;
  name: string;
  converter: number;
};

/** Where plugin enablement lives, by kind ("global_plugins_file"); never a path. */
export type PluginStateLocation = {
  kind: string;
};

export type PluginInfo = {
  manifest: PluginManifest;
  // Builtin plugins ship with Core; the others were supplied by the host.
  builtin: boolean;
  enabled: boolean;
  // One of PluginState, or a state this Desktop does not know yet (shown as unknown).
  state: string;
  // A closed code (PLUGIN_FAILURE_RECORDED) when a start, stop, hook or panic failure is recorded;
  // Failures counts them since open, lastFailureAt is the RFC 3339 instant of the last one.
  error?: string;
  failures: number;
  lastFailureAt?: string;
  // ImportSource describes the source a session-import plugin provides.
  importSource?: PluginImportSource;
};

export type PluginCatalog = {
  // The plugin API version, not the Host's.
  apiVersion: number;
  plugins: PluginInfo[];
  // False while the global enablement document cannot be read: every plugin then counts as
  // enabled and enablement changes are refused until it is fixed or removed.
  stateReadable: boolean;
  // The kind of location that records disabled plugins, absent when none is configured.
  statePath?: PluginStateLocation;
  // A closed code (PLUGIN_STATE_UNREADABLE) the page localizes.
  stateError?: string;
  // DESK-W3 Plugins: the daemon's observed runtime, separate from desired enablement.
  runtime?: PluginsRuntimeStatus;
};

// DESK-W3 Plugins
export type PluginRuntimeStatus = {
  pluginId: string;
  enabled: boolean;
  state: string;
  instanceGeneration: string;
  leasedHandles: number;
  failures: number;
  pending: boolean;
};

export type PluginsRuntimeStatus = {
  observedGeneration: string;
  plugins: PluginRuntimeStatus[];
};

export type PluginContributionTarget = {
  pluginId: string;
  pluginInstanceGeneration: string;
  contributionId: string;
  actionId: string;
};

export type PluginContribution = Omit<PluginContributionTarget, "actionId"> & {
  contributionApiVersion: number;
  requiredContributionVersion: number;
  renderer: string;
  available: boolean;
  reason?: string;
  actions: { id: string; kind: string }[];
};

export type PluginDeclarativeCatalog = { contributions: PluginContribution[] };

export type PluginDeclarativePage = {
  pluginInstanceGeneration: string;
  rows: Record<string, string>[];
  complete: boolean;
  omitted: boolean;
  nextCursor?: string;
};

export type PluginDeclarativeActionResult = { pluginInstanceGeneration: string; applied: boolean };

// —— Execution notebooks (Core runtime/execution_notebooks.go) ——
// The document is the standard ipynb 4.5 shape; the `lc` extension carries the per-cell language,
// the last execution's status and the artifact references Core recorded.

export type NotebookCellKind = "code" | "markdown" | "raw";

export type NotebookCellStatus = "idle" | "running" | "ok" | "error" | "cancelled" | "skipped";

export type NotebookOutputExtension = {
  artifactId?: string;
  sessionId?: string;
  mime?: string;
  size?: number;
  sha256?: string;
  truncated?: boolean;
  /** The bytes live only in the kernel that produced them: readable now, not after a restart. */
  notDurable?: boolean;
};

export type NotebookOutputMetadata = {
  /** Core's extension: written inside metadata, the only extra key nbformat allows on an output. */
  lc?: NotebookOutputExtension;
  [key: string]: unknown;
};

export type NotebookOutput = {
  output_type: "stream" | "display_data" | "execute_result" | "error";
  name?: string;
  text?: string;
  /**
   * The mime bundle. A payload is text (a string) or, for a notebook written elsewhere, any JSON
   * value; the page renders the text ones and never mounts HTML.
   */
  data?: Record<string, string | Record<string, unknown>>;
  metadata?: NotebookOutputMetadata;
  execution_count?: number | null;
  ename?: string;
  evalue?: string;
  traceback?: string[];
};

export type NotebookCellExtension = {
  language?: string;
  status?: NotebookCellStatus;
  startedAt?: string;
  durationMs?: number;
  kernel?: string;
  generation?: number;
  requestId?: string;
  exitCode?: number;
  stateStatus?: string;
  partialEffects?: boolean;
  truncated?: boolean;
};

export type NotebookCellMetadata = {
  lc?: NotebookCellExtension;
  [key: string]: unknown;
};

export type NotebookCell = {
  cell_type: NotebookCellKind;
  id: string;
  metadata: NotebookCellMetadata;
  source: string;
  execution_count?: number | null;
  outputs?: NotebookOutput[];
  attachments?: Record<string, Record<string, string>>;
};

export type NotebookHistoryEntry = {
  cellId: string;
  language: string;
  status: string;
  kernel?: string;
  generation?: number;
  executionCount?: number;
  startedAt?: string;
  durationMs?: number;
  exitCode?: number;
  artifacts?: string[];
};

export type NotebookExtension = {
  defaultLanguage?: string;
  runtimes?: Record<string, string>;
  executionCount?: number;
  history?: NotebookHistoryEntry[];
};

export type NotebookDocument = {
  nbformat: number;
  nbformat_minor: number;
  metadata: {
    kernelspec?: { name: string; display_name?: string; language?: string };
    language_info?: { name?: string; version?: string };
    lc?: NotebookExtension;
    [key: string]: unknown;
  };
  cells: NotebookCell[];
};

export type ExecutionNotebook = {
  id: string;
  sessionId: string;
  title: string;
  version: number;
  updatedAt: string;
  updatedBy: string;
  document: NotebookDocument;
};

export type ExecutionNotebookInfo = {
  id: string;
  sessionId: string;
  title: string;
  version: number;
  bytes: number;
  updatedAt: string;
  updatedBy: string;
  /** Set when the session is withdrawn as a source: identity and version, no title. */
  withdrawn?: boolean;
};

export type ExecutionRuntimeInfo = {
  id: string;
  language: string;
  version: string;
  runtimeVersion: string;
};

export type ExecutionKernel = {
  language: string;
  runtimeId: string;
  sessionId: string;
  state: string;
  generation: number;
  alive: boolean;
  /**
   * When Core created the kernel. Kernels of one language are ordered by it, oldest first: the
   * current kernel is the newest live one. Generation counts the restarts of one kernel, so it never
   * orders two kernels and is never used to pick "the" kernel.
   */
  createdAt: string;
};

/** One run of a notebook that is in flight in Core right now. */
export type ExecutionNotebookRun = {
  notebookId: string;
  /** The cell being executed; absent for a whole-notebook run. */
  cellId?: string;
  replay: boolean;
  startedAt: string;
};

export type ExecutionArtifactData = {
  artifactId: string;
  sessionId: string;
  cellId: string;
  mime: string;
  size: number;
  sha256: string;
  createdAt: string;
  /** The bytes, base64 (Wails carries []byte as base64 JSON). */
  data: string;
};

export type EvalConfig = {
  enabled: boolean;
  python: string;
  javascript: string;
  pythonExplicit: boolean;
  javascriptExplicit: boolean;
  // The daemon answered: the executables stay its own and runtimes lists what it resolved.
  daemon?: boolean;
  runtimes?: ExecutionRuntimeInfo[];
};

// DESK-W3 MCP
export type DaemonMCPTransport = "stdio" | "streamable-http";
export type DaemonMCPRecord = {
  serverId: string;
  name?: string;
  transport: DaemonMCPTransport;
  commandMasked: boolean;
  argsMasked: boolean;
  urlMasked: boolean;
  env: Record<string, { masked: boolean }>;
  headers: Record<string, { masked: boolean }>;
  protocolMode: MCPProtocolMode;
  disabled: boolean;
  hostOnly: boolean;
  tools: NonNullable<MCPConfig["tools"]>;
  include: string[];
  session?: { argument: string; startTool?: string; sessionIdField?: string; stopTool?: string; stopArgument?: string };
  scope: "global" | "workspace";
  effectiveScope: "global" | "workspace";
  shadowed: boolean;
  blockedByTrust: boolean;
};

export type DaemonMCPScopeView = {
  scopeKind: "global" | "workspace" | "effective";
  scopeDigest: string;
  scopeRevision: string;
  configGeneration: string;
  attachmentId: string;
  records: DaemonMCPRecord[];
};

export type DaemonMCPSecretPatch = { preserveExisting: true } | { value: string } | { remove: true };
export type DaemonMCPRecordPatch = {
  serverId: string;
  name?: string;
  transport?: DaemonMCPTransport;
  command?: string;
  args?: string[];
  url?: string;
  protocolMode?: MCPProtocolMode;
  disabled?: boolean;
  env?: Record<string, DaemonMCPSecretPatch>;
  headers?: Record<string, DaemonMCPSecretPatch>;
  include?: string[];
  tools?: NonNullable<MCPConfig["tools"]>;
};

export type DaemonMCPChange = {
  scope: MCPDefinedScope;
  attachmentId: string;
  expectedDigest: string;
  serverId: string;
  record?: DaemonMCPRecordPatch;
};

export type DaemonMCPMutationResult = {
  persisted: { digest: string; configGeneration: string };
  reload: { required: boolean; reconciledWorkspaces: { workspaceId: string; degraded: boolean }[] };
};

// DESK-W3 Program DAP
export type { ProgramDebugRef, ProgramDebugOutputBatch, ProgramDebugOutputItem } from "./lib/program-debug-types";

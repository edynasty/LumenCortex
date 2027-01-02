import type { ContextGraphView, ExecutionResource } from "./context-evidence-types";
import type { MuseAccess, MuseRequest, MuseResponse } from "./muse-types";
import type { HubCommand, HubCommandOutcome, HubEventNotice, HubTaskSpec, HubView, WorkerMessage, WorkerMessagePage } from "./hub-types";
import type { ProgramDebugHost, ProgramDebugState, ProgramDebugGrant, ProgramDebugSession, ProgramDebugStart, ProgramDebugControl, ProgramBreakpoint, ProgramDebugView, ProgramDebugStop, ProgramDebugStopResult, ProgramDebugBreakpointResult, ProgramDebugExceptionResult, ProgramDebugEvaluation } from "./program-debug-types";
// DESK-W3 Program DAP
import type { ProgramDebugOutputBatch } from "./program-debug-types";
import { noteDiscoveryChanged, noteProjectOpened } from "./debug-discovery";
import type { EvalKernel, EvalKernelInput, EvalKernelInspection, EvalKernelResult, EvalKernelInterruptOutcome, ProcessInfo } from "./eval-kernel-types";
import type { WriteLease, ReleaseWriteLeaseRequest } from "./editing-types";
import type { WorktreeVault, WorktreeVaultItem } from "./worktree-vault-types";
import type { DaemonDrainAction, DaemonDrainOutcome, DaemonStatus } from "./daemon-types";
// DESK-W3 Plugins
import type { PluginContributionTarget, PluginDeclarativeActionResult, PluginDeclarativeCatalog, PluginDeclarativePage } from "../types";
import type {
  AgentCatalog,
  AgentConfig,
  HarnessCatalogEntry,
  HarnessDescriptor,
  HarnessSetting,
  HarnessView,
  AgentEntry,
  FileResult,
  DirListing,
  FileRead,
  GitActionResult,
  GitCommitDetail,
  GitDiff,
  GitHistory,
  GitStatus,
  LSPConfig,
  LSPDiagnosticsResult,
  LSPServerStatus,
  LSPStatus,
  MCPAgentTool,
  MCPConfig,
  CheckArtifact,
  CheckResult,
  ChecksInfo,
  CheckAcceptanceTarget,
  MCPConfigScope,
  MCPStatus,
  DaemonMCPChange,
  DaemonMCPMutationResult,
  DaemonMCPScopeView,
  MessagePage,
  ImportListOptions,
  ImportPreview,
  ImportResult,
  ImportSessionSummary,
  ImportSource,
  PluginCatalog,
  AgentConcurrency,
  BuildInfo,
  UpdateAction,
  UpdateState,
  ConfigState,
  CredentialStatus,
  EffectivePrompt,
  ReasoningEffortChoices,
  EffectivePromptRequest,
  ProviderCatalogDocument,
  ProviderCatalogScope,
  ProviderConnectionResult,
  ProviderModelsResult,
  SearchResult,
  RuntimeEvent,
  RuntimeEventSearchPage,
  RuntimeEventSearchQuery,
  HostEventsPage,
  StopOutcome,
  RuntimeEventDetails,
  SessionContextWindow,
  SessionVerification,
  AgentDebugSnapshot, AgentDebugCommand, AgentDebugWatchBatch,
  Session,
  SessionPage,
  SessionMembershipEntry,
  RecoveryCapabilities,
  RecoveryPlanEntry,
  RecoverySubject,
  RecoveryEffect,
  RecoveryObservation,
  RecoveryCurrentEffect,
  RecoveryReadObservation,
  RecoveryCommandRef,
  RecoveryDecision,
  RecoveryCommandResult,
  RecoveryWriteRequest,
  SessionPresentationResult,
  StartOutcome,
  Skill,
  SkillContentIdentity,
  SkillScope,
  SessionRuntime,
  SessionUIPatch,
  ShellResult,
  SubagentTreeView,
  ExecutionTask,
  TaskNoteEdit,
  TaskReferenceEdit,
  TaskResolutionState,
  TaskStateInfo,
  ThreadNoteView,
  ToolPermissions,
  SessionCheckpoint,
  EvalConfig,
  ExecutionArtifactData,
  ExecutionKernel,
  ExecutionNotebook,
  ExecutionNotebookRun,
  ExecutionNotebookInfo,
  ExecutionRuntimeInfo,
  NotebookCell,
  WorkspaceState,
  Health,
  WorkflowSummary,
  WorktreeApplyResult,
  WorktreeVerifyApplyRequest,
  DeliveryAccess,
  DispatchHoldQuery,
  DispatchHoldResolution,
  HubRespawnDriftedRequest,
  DispatchHoldPage,
  DispatchHoldReceipt,
  WorktreeApplyResolution,
  WorktreesVerifyApplyView,
  WorktreeCleanup,
  WorktreeCleanupOutcome,
  WorktreeConflictReport,
  WorktreeHandoffPlan,
  WorktreeInspection,
  DeleteSessionOutcome,
  ProjectState,
  GateApproval,
  IslandConfig,
  ReplyNotice,
} from "../types";

import { HostEventsHistoryError } from "./host-events-history-error";
import type { HostEventsHistoryRefusal, HostEventsHistoryResult } from "./host-events-history-error";
export type { HostEventsHistoryRefusal, HostEventsHistoryResult } from "./host-events-history-error";
export { HostEventsHistoryError, isHostEventsHistoryError, isTerminalHostEventsHistoryError } from "./host-events-history-error";

export type AppAPI = {
  GetMuseAccess(): Promise<MuseAccess>;
  MuseCall(request: MuseRequest): Promise<MuseResponse>;
  ConfigureHub(id: string, specs: HubTaskSpec[]): Promise<void>;
  GetHubView(id: string): Promise<HubView>;
  ControlHub(command: HubCommand): Promise<HubCommandOutcome>;
  StartHubEvents(sessionId: string, after: string): Promise<number>;
  StopHubEvents(): Promise<void>;
  WatchSessionEvents(sessionId: string): Promise<void>;
  WatchReplies(generation: number, sessionIds: string[]): Promise<void>;
  SendWorkerMessage(root: string, recipient: string, id: string, body: string): Promise<WorkerMessage>;
  GetWorkerMessages(root: string, after: string): Promise<WorkerMessagePage>;
  ResumeRuntimeEvents(query: RuntimeEventSearchQuery): Promise<RuntimeEventSearchPage & { refusal?: HostEventsHistoryRefusal }>;
  GetEventsHistory(sessionId: string, after: string, limit: number): Promise<HostEventsHistoryResult>;
  GetRuntimeEventDetails(sessionId: string, eventId: string): Promise<RuntimeEventDetails>;
  GetContextGraph(sessionId: string): Promise<ContextGraphView>;
  GetSessionContextWindow(sessionId: string): Promise<SessionContextWindow>;
  GetVerification(sessionId: string): Promise<SessionVerification>;
  ExecutionResources(sessionId: string): Promise<ExecutionResource[]>;
  GetAgentDebugSnapshot(sessionId: string): Promise<AgentDebugSnapshot>;
  WatchAgentDebug(sessionId: string, runId: string, afterRevision: string): Promise<AgentDebugWatchBatch>;
  ControlAgentDebug(command: AgentDebugCommand): Promise<AgentDebugSnapshot>;
  GetProgramDebugHost(): Promise<ProgramDebugHost>;
  GetProgramDebugState(id: string): Promise<ProgramDebugState>;
  SetProgramDebugGrant(id: string, grant: ProgramDebugGrant): Promise<void>;
  StartProgramDebug(options: ProgramDebugStart): Promise<ProgramDebugSession>;
  TakeoverProgramDebug(control: ProgramDebugControl, owner: string): Promise<ProgramDebugSession>;
  ControlAndWaitProgramDebug(control: ProgramDebugControl, timeoutSec: number, async: boolean, terminateDebuggee: boolean): Promise<ProgramDebugStop>;
  StopProgramDebug(control: ProgramDebugControl, terminateDebuggee: boolean): Promise<ProgramDebugStopResult>;
  SetProgramBreakpoints(control: ProgramDebugControl, path: string, points: ProgramBreakpoint[]): Promise<ProgramDebugBreakpointResult>;
  SetProgramExceptionBreakpoints(control: ProgramDebugControl, filters: string[]): Promise<ProgramDebugExceptionResult>;
  InspectProgramDebug(control: ProgramDebugControl, kind: string, reference: number, start: number, count: number): Promise<ProgramDebugView>;
  EvaluateProgramDebug(control: ProgramDebugControl, frame: number, expression: string, sideEffects: boolean): Promise<ProgramDebugEvaluation>;
  ProcessCensus(sessionId: string): Promise<ProcessInfo[]>;
  EvalKernels(sessionId: string): Promise<EvalKernel[]>;
  CreateEvalKernel(sessionId: string, runtimeId: string): Promise<EvalKernel>;
  ExecuteEvalKernel(sessionId: string, kernelId: string, code: string, inputs: EvalKernelInput[], generation: number): Promise<EvalKernelResult>;
  InspectEvalKernel(sessionId: string, kernelId: string, names: string[], limit: number): Promise<EvalKernelInspection>;
  RestartEvalKernel(sessionId: string, kernelId: string): Promise<EvalKernel>;
  ResetEvalKernel(sessionId: string, kernelId: string): Promise<EvalKernel>;
  InterruptEvalKernel(sessionId: string, kernelId: string, requestId: string, generation: number): Promise<EvalKernelInterruptOutcome>;
  CloseEvalKernel(sessionId: string, kernelId: string): Promise<void>;
  WriteLeases(): Promise<WriteLease[]>;
  ReleaseWriteLease(request: ReleaseWriteLeaseRequest): Promise<void>;
  GetFileRevision(path: string): Promise<string>;
  GetEditDiff(path: string, beforeRev: string, afterRev: string): Promise<string>;
  PickWorkspace(): Promise<WorkspaceState>;
  OpenWorkspace(path: string): Promise<WorkspaceState>;
  NoProjectDir(): Promise<string>;
  ListProjects(paths: string[]): Promise<void>;
  ShowThread(sessionId: string): Promise<void>;
  UpdateListedSession(path: string, sessionId: string, patch: SessionUIPatch): Promise<SessionPresentationResult>;
  StopListedSession(path: string, sessionId: string): Promise<StopOutcome>;
  ApproveListedGate(path: string, sessionId: string, gateId: string): Promise<GateApproval>;
  ConfigureIsland(config: IslandConfig): Promise<void>;
  MissingDirectories(paths: string[]): Promise<string[]>;
  GetState(): Promise<WorkspaceState>;
  GetHealth(): Promise<Health | null>;
  ListSessions(limit: number, pageToken: string): Promise<SessionPage>;
  ConfirmSessionMembership(generation: number, sessionIds: string[]): Promise<SessionMembershipEntry[]>;
  RecoveryChildCapabilityStatus(generation: number): Promise<RecoveryCapabilities>;
  RecoveryChildPlan(generation: number, parentId: string, cursor: string): Promise<{ entries: RecoveryPlanEntry[]; next?: string }>;
  RecoveryChildEffects(generation: number, req: RecoverySubject & { cursor: string }): Promise<{ effects: RecoveryEffect[]; next?: string }>;
  RecoveryChildInspections(generation: number, req: RecoverySubject & { cursor: string }): Promise<{ records: RecoveryObservation[]; next?: string }>;
  RecoveryChildInspection(generation: number, req: RecoverySubject & { recordId: string }): Promise<{ record: RecoveryObservation; current: RecoveryCurrentEffect }>;
  RecoveryChildReadObservation(generation: number, req: RecoverySubject & { requestId: string; toolCallId: string }): Promise<RecoveryReadObservation>;
  RecoveryChildDecision(generation: number, parentId: string, childId: string, ref: RecoveryCommandRef): Promise<RecoveryDecision>;
  RecoveryChildInspectCommand(generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest): Promise<RecoveryCommandResult<unknown>>;
  RecoveryChildReviewCommand(generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest): Promise<RecoveryCommandResult<unknown>>;
  RecoveryChildReconcileCommand(generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest): Promise<RecoveryCommandResult<unknown>>;
  RecoveryChildAuthorizeCommand(generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest): Promise<RecoveryCommandResult<unknown>>;
  RecoveryChildRecoverCommand(generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest): Promise<RecoveryCommandResult<unknown>>;
  GetSession(sessionId: string): Promise<Session>;
  UpdateSessionUI(sessionId: string, patch: SessionUIPatch): Promise<SessionPresentationResult>;
  CreateSession(goal: string): Promise<Session>;
  CreateSessionWithRuntime(goal: string, paths: string[], runtimeKind: string, base: string): Promise<Session>;
  CreateHarnessSession(goal: string, paths: string[], runtimeKind: string, base: string, harness: string, generation: number): Promise<Session>;
  ListHarnesses(generation: number): Promise<HarnessDescriptor[]>;
  HarnessCatalog(refresh: "" | "stale" | "all", generation: number): Promise<HarnessCatalogEntry[]>;
  DiscoverHarness(sessionId: string, harness: string, settings: HarnessSetting[], generation: number): Promise<HarnessView>;
  HarnessState(sessionId: string): Promise<HarnessView>;
  AnswerHarnessPermission(sessionId: string, runId: string, permissionId: string, optionId: string): Promise<HarnessView>;
  GetSessionRuntime(sessionId: string): Promise<SessionRuntime>;
  InspectSessionWorktree(sessionId: string): Promise<WorktreeInspection>;
  ListWorktreeVault(generation: number): Promise<WorktreeVault>;
  InspectWorktreeVault(generation: number, id: string): Promise<WorktreeVaultItem>;
  RemoveSessionWorktree(sessionId: string, cleanup: WorktreeCleanup): Promise<WorktreeCleanupOutcome>;
  DeleteSession(sessionId: string, cleanup: WorktreeCleanup): Promise<DeleteSessionOutcome>;
  WorktreeConflicts(): Promise<WorktreeConflictReport>;
  WorktreeHandoffPlan(sessionId: string): Promise<WorktreeHandoffPlan>;
  ApplySessionWorktree(sessionId: string): Promise<WorktreeApplyResult>;
  VerifyAndApplySessionWorktree(generation: number, ref: RecoveryCommandRef, req: WorktreeVerifyApplyRequest): Promise<WorktreesVerifyApplyView>;
  DeliveryAccess(generation: number): Promise<DeliveryAccess>;
  PendingWorktreeApply(generation: number): Promise<WorktreesVerifyApplyView | null>;
  DispatchHolds(generation: number, req: DispatchHoldQuery): Promise<DispatchHoldPage>;
  ResolveDispatchHold(generation: number, ref: RecoveryCommandRef, req: DispatchHoldResolution): Promise<DispatchHoldReceipt>;
  RespawnDriftedHubTask(generation: number, ref: RecoveryCommandRef, req: HubRespawnDriftedRequest): Promise<HubCommandOutcome>;
  ResolveWorktreeApply(generation: number, ref: RecoveryCommandRef, req: WorktreeApplyResolution): Promise<WorktreesVerifyApplyView>;
  PickContextFiles(): Promise<string[]>;
  PickContextDirectory(): Promise<string[]>;
  MessagePage(sessionId: string, beforeSeq: number, limit: number): Promise<MessagePage>;
  DiscoverProviderModels(scope: ProviderCatalogScope, providerId: string): Promise<ProviderModelsResult>;
  TestProviderConnection(scope: ProviderCatalogScope, providerId: string, draftApiKey: string): Promise<ProviderConnectionResult>;
  GetConfigState(): Promise<ConfigState>;
  TrustWorkspace(globalDigest: string, generation: number): Promise<ConfigState>;
  SaveConcurrency(globalDigest: string, limits: AgentConcurrency): Promise<ConfigState>;
  GetProviderCatalogScope(scope: ProviderCatalogScope): Promise<ProviderCatalogDocument>;
  GetReasoningFormats(pkg: string): Promise<string[]>;
  GetReasoningEfforts(pkg: string): Promise<ReasoningEffortChoices>;
  GetEffectivePrompt(req: EffectivePromptRequest): Promise<EffectivePrompt>;
  GetProviderCredentialStatus(scope: ProviderCatalogScope, providerID: string): Promise<CredentialStatus>;
  SaveProviderCredential(scope: ProviderCatalogScope, providerID: string, apiKey: string): Promise<CredentialStatus>;
  RemoveProviderCredential(scope: ProviderCatalogScope, providerID: string): Promise<CredentialStatus>;
  SaveProviderCatalogScope(scope: ProviderCatalogScope, doc: ProviderCatalogDocument): Promise<ProviderCatalogDocument>;
  StartAgent(sessionId: string, config: AgentConfig): Promise<StartOutcome>;
  ContinueAgent(sessionId: string, content: string, config: AgentConfig): Promise<StartOutcome>;
  StartProposedTask(parentSessionId: string, taskId: string): Promise<ExecutionTask>;
  CancelSubtree(sessionId: string): Promise<StopOutcome>;
  GetWorkflowSummary(sessionId: string): Promise<WorkflowSummary | null>;
  ApproveWorkflowGate(sessionId: string, gateId: string, shown: WorkflowSummary): Promise<WorkflowSummary>;
  GetTaskState(sessionId: string): Promise<TaskStateInfo>;
  SetTaskBrief(sessionId: string, brief: string): Promise<TaskStateInfo>;
  EditTaskReference(sessionId: string, edit: TaskReferenceEdit): Promise<TaskStateInfo>;
  EditTaskNote(sessionId: string, edit: TaskNoteEdit): Promise<TaskStateInfo>;
  ThreadNotes(sessionId: string): Promise<ThreadNoteView[]>;
  ResolveThread(sessionId: string, state: TaskResolutionState): Promise<TaskStateInfo>;
  ResetContext(sessionId: string): Promise<TaskStateInfo>;
  GetSessionChecks(sessionId: string): Promise<ChecksInfo>;
  GetCheckResults(sessionId: string, beforeSeq: number, limit: number): Promise<CheckResult[] | null>;
  GetCheckArtifact(sessionId: string, hash: string): Promise<CheckArtifact>;
  AcceptCheck(sessionId: string, checkId: string, target: CheckAcceptanceTarget): Promise<CheckResult>;
  SearchText(query: string, path: string, limit: number): Promise<SearchResult>;
  SessionSearchText(sessionId: string, query: string, path: string, limit: number): Promise<SearchResult>;
  FindFiles(pattern: string, path: string, limit: number): Promise<FileResult>;
  SessionFindFiles(sessionId: string, pattern: string, path: string, limit: number): Promise<FileResult>;
  ListDir(path: string): Promise<DirListing>;
  SessionListDir(sessionId: string, path: string): Promise<DirListing>;
  ReadWorkspaceFile(path: string): Promise<FileRead>;
  SessionReadWorkspaceFile(sessionId: string, path: string): Promise<FileRead>;
  RevealInFinder(path: string): Promise<void>;
  SessionRevealInFinder(sessionId: string, path: string): Promise<void>;
  TerminalStart(cwd: string, cols: number, rows: number): Promise<string>;
  SessionTerminalStart(sessionId: string, cols: number, rows: number): Promise<string>;
  TerminalWrite(id: string, data: string): Promise<void>;
  TerminalResize(id: string, cols: number, rows: number): Promise<void>;
  TerminalClose(id: string): Promise<void>;
  GitHistory(sessionId: string, ref: string, limit: number): Promise<GitHistory>;
  GitCommitDetail(sessionId: string, hash: string): Promise<GitCommitDetail>;
  GitStatus(): Promise<GitStatus>;
  SessionGitStatus(sessionId: string): Promise<GitStatus>;
  GitDiff(path: string, staged: boolean): Promise<GitDiff>;
  SessionGitDiff(sessionId: string, path: string, staged: boolean): Promise<GitDiff>;
  GitStage(path: string): Promise<GitActionResult>;
  SessionGitStage(sessionId: string, path: string): Promise<GitActionResult>;
  GitUnstage(path: string): Promise<GitActionResult>;
  SessionGitUnstage(sessionId: string, path: string): Promise<GitActionResult>;
  GitRevert(path: string): Promise<GitActionResult>;
  SessionGitRevert(sessionId: string, path: string): Promise<GitActionResult>;
  GitCommit(message: string): Promise<GitActionResult>;
  SessionGitCommit(sessionId: string, message: string): Promise<GitActionResult>;
  GitPush(): Promise<GitActionResult>;
  SessionGitPush(sessionId: string): Promise<GitActionResult>;
  RunShell(sessionId: string, command: string): Promise<ShellResult>;
  StartLSP(sessionId: string, config: LSPConfig): Promise<LSPStatus>;
  StopLSP(sessionId: string): Promise<void>;
  GetLSPStatus(sessionId: string): Promise<LSPServerStatus[]>;
  // DESK-W3 LSP
  GetLSPDiagnosticsStatus(sessionId: string, path: string, language: string, syncDisk: boolean): Promise<LSPDiagnosticsResult>;
  GetMCPConfigsScope(scope: MCPConfigScope): Promise<MCPConfig[]>;
  SaveMCPConfigScope(scope: MCPConfigScope, config: MCPConfig): Promise<void>;
  DeleteMCPConfigScope(scope: MCPConfigScope, id: string): Promise<void>;
  StartMCP(sessionId: string, serverId: string): Promise<MCPStatus>;
  StopMCP(sessionId: string, serverId: string): Promise<void>;
  GetMCPStatuses(sessionId: string): Promise<MCPStatus[]>;
  GetMCPTools(sessionId: string): Promise<MCPAgentTool[]>;
  GetSubagentTree(parentSessionId: string): Promise<SubagentTreeView>;
  GetSessionCheckpoints(sessionId: string, limit: number): Promise<SessionCheckpoint[]>;
  RefreshMCPTools(sessionId: string, serverId: string): Promise<void>;
  MCPConfigScopeView(scope: MCPConfigScope): Promise<DaemonMCPScopeView | null>;
  ApplyMCPConfigChange(change: DaemonMCPChange): Promise<DaemonMCPMutationResult>;
  GetSkills(scope: SkillScope): Promise<Skill[]>;
  GetSkillContent(identity: SkillContentIdentity): Promise<string>;
  SaveSkill(scope: SkillScope, id: string, content: string): Promise<void>;
  DeleteSkill(scope: SkillScope, id: string): Promise<void>;
  SetSkillEnabled(scope: SkillScope, id: string, enabled: boolean): Promise<void>;
  GetToolPermissions(): Promise<ToolPermissions>;
  SaveToolPermissions(value: ToolPermissions): Promise<ToolPermissions>;
  GetAgents(): Promise<AgentCatalog>;
  GetAgentPresets(): Promise<AgentEntry[]>;
  ImportSources(): Promise<ImportSource[]>;
  ListImportSessions(source: string, opts: ImportListOptions): Promise<ImportSessionSummary[]>;
  PreviewImport(source: string, path: string): Promise<ImportPreview>;
  ImportSession(source: string, path: string): Promise<ImportResult>;
  Plugins(): Promise<PluginCatalog>;
  SetPluginEnabled(id: string, enabled: boolean): Promise<void>;
  // DESK-W3 Plugins
  PluginDeclarativeCatalog(): Promise<PluginDeclarativeCatalog>;
  PluginDeclarativeData(target: PluginContributionTarget, cursor: string): Promise<PluginDeclarativePage>;
  PluginDeclarativeAction(target: PluginContributionTarget, params: Record<string, string>): Promise<PluginDeclarativeActionResult>;
  GetBuildInfo(): Promise<BuildInfo>;
  GetUpdateState(): Promise<UpdateState>;
  UpdateAction(action: UpdateAction): Promise<UpdateState>;
  SaveAgent(globalDigest: string, agent: AgentEntry): Promise<AgentCatalog>;
  DeleteAgent(globalDigest: string, id: string): Promise<AgentCatalog>;
  ExecutionNotebooks(sessionId: string): Promise<ExecutionNotebookInfo[]>;
  ExecutionNotebook(sessionId: string, ref: string): Promise<ExecutionNotebook>;
  ExecutionRuntimes(): Promise<ExecutionRuntimeInfo[]>;
  ExecutionKernels(sessionId: string): Promise<ExecutionKernel[]>;
  ExecutionNotebookRuns(sessionId: string): Promise<ExecutionNotebookRun[]>;
  CreateExecutionNotebook(sessionId: string, title: string, language: string): Promise<ExecutionNotebook>;
  DeleteExecutionNotebook(sessionId: string, ref: string): Promise<void>;
  AddExecutionCell(sessionId: string, ref: string, cell: NotebookCell, index: number, expectedVersion: number): Promise<ExecutionNotebook>;
  UpdateExecutionCell(sessionId: string, ref: string, cell: NotebookCell, expectedVersion: number): Promise<ExecutionNotebook>;
  DeleteExecutionCell(sessionId: string, ref: string, cellId: string, expectedVersion: number): Promise<ExecutionNotebook>;
  MoveExecutionCell(sessionId: string, ref: string, cellId: string, index: number, expectedVersion: number): Promise<ExecutionNotebook>;
  RunExecutionCell(sessionId: string, ref: string, cellId: string): Promise<ExecutionNotebook>;
  RunExecutionNotebook(sessionId: string, ref: string, replay: boolean): Promise<ExecutionNotebook>;
  InterruptExecutionNotebook(sessionId: string, ref: string): Promise<void>;
  ResetExecutionKernel(sessionId: string, language: string): Promise<void>;
  CloseExecutionKernel(sessionId: string, language: string): Promise<void>;
  ExecutionArtifact(sessionId: string, evalSessionId: string, artifactId: string): Promise<ExecutionArtifactData>;
  StoredExecutionArtifact(sessionId: string, artifactId: string): Promise<ExecutionArtifactData>;
  GetEvalConfig(): Promise<EvalConfig>;
  PickNotebookFile(): Promise<string>;
  PickNotebookExportPath(defaultName: string): Promise<string>;
  ImportExecutionNotebook(sessionId: string, title: string, path: string): Promise<ExecutionNotebook>;
  ExportExecutionNotebook(sessionId: string, ref: string, path: string): Promise<string>;
  TitleBarDoubleClick(): Promise<void>;
  SetMenuLocale(locale: string): Promise<boolean>;
  HideWindow(): Promise<void>;
  // DESK-W3 Program DAP
  SetDaemonProgramDebugDiscovery(on: boolean, expectedRevision: string): Promise<ProgramDebugHost>;
  ReadProgramDebugOutput(control: ProgramDebugControl, offset: string): Promise<ProgramDebugOutputBatch>;
  // DESK-W3 daemon (DT-08)
  GetDaemonStatus(): Promise<DaemonStatus>;
  DrainDaemon(action: DaemonDrainAction, confirm: boolean, commandId: string): Promise<DaemonDrainOutcome>;
  // DESK-W3 Terminal
  ListManagedTerminals(): Promise<ManagedTerminal[] | null>;
  AttachManagedTerminal(id: string, observer: string, offset: string, generation: number): Promise<void>;
  DetachManagedTerminal(id: string, observer: string): Promise<void>;
};

declare global {
  interface Window {
    go?: { main?: { App?: AppAPI } };
    runtime?: {
      EventsOn?: (name: string, callback: (...args: unknown[]) => void) => unknown;
      EventsOff?: (name: string) => void;
      WindowSetBackgroundColour?: (r: number, g: number, b: number, a: number) => void;
    };
  }
}

function api(): AppAPI {
  const app = window.go?.main?.App;
  if (!app) {
    throw new Error("Wails bridge is not available. Run the UI through 'wails dev'.");
  }
  return app;
}

export const bridge = {
  museAccess: () => api().GetMuseAccess(),
  museCall: (request: MuseRequest) => api().MuseCall(request),
  configureHub: (id: string, specs: HubTaskSpec[]) => api().ConfigureHub(id, specs),
  hubView: (id: string) => api().GetHubView(id),
  controlHub: (command: HubCommand) => api().ControlHub(command),
  /** Replaces the window's Hub stream with one resuming after the page's applied cursor ("" starts at the end); returns the stream's number, which its notices on `onHubEvent` carry. */
  startHubEvents: (sessionId: string, after = "") => api().StartHubEvents(sessionId, after),
  stopHubEvents: () => api().StopHubEvents(),
  /** Replaces the window's watched-session stream ("" stops it); its events arrive on `onRuntimeEvent`. */
  watchSessionEvents: (sessionId: string) => api().WatchSessionEvents(sessionId),
  /** The threads of the open project whose live answer the window shows (at most 8); their notices arrive on `onReply`. */
  watchReplies: (generation: number, sessionIds: string[]) => api().WatchReplies(generation, sessionIds),
  sendWorkerMessage: (root: string, recipient: string, id: string, body: string) => api().SendWorkerMessage(root, recipient, id, body),
  workerMessages: (root: string, after = "") => api().GetWorkerMessages(root, after),
  resumeRuntimeEvents: async (query: RuntimeEventSearchQuery): Promise<RuntimeEventSearchPage> => {
    const result = await api().ResumeRuntimeEvents(query);
    if (result.refusal) throw new HostEventsHistoryError(result.refusal);
    return result;
  },
  /**
   * One page of durable history through the Host (events.history); the timeline's search goes to
   * `resumeRuntimeEvents` instead. A refused read arrives in the result's `refusal` and is thrown as
   * `HostEventsHistoryError` (stable `code`, `retry`, readable message) — classify it with
   * `isTerminalHostEventsHistoryError`, never by its text. A cursor the Host cannot resume is not a
   * refusal: the page still resolves, with `reset` naming the reason.
   */
  eventsHistory: async (sessionId: string, after: string, limit: number): Promise<HostEventsPage> => {
    const result = await api().GetEventsHistory(sessionId, after, limit);
    if (result.refusal) throw new HostEventsHistoryError(result.refusal);
    return result;
  },
  runtimeEventDetails: (sessionId: string, eventId: string) => api().GetRuntimeEventDetails(sessionId, eventId),
  contextGraph: (sessionId: string) => api().GetContextGraph(sessionId),
  sessionContextWindow: (sessionId: string) => api().GetSessionContextWindow(sessionId),
  verification: (sessionId: string) => api().GetVerification(sessionId),
  executionResources: (sessionId: string) => api().ExecutionResources(sessionId),
  // Core's supervised-process census of the session: kernels, adapters, jobs, hooks.
  processCensus: (sessionId: string) => api().ProcessCensus(sessionId),
  agentDebugSnapshot: (sessionId: string) => api().GetAgentDebugSnapshot(sessionId),
  controlAgentDebug: (command: AgentDebugCommand) => api().ControlAgentDebug(command),
  watchAgentDebug: (sessionId: string, runId: string, afterRevision: string) => api().WatchAgentDebug(sessionId, runId, afterRevision),
  programDebugHost: () => api().GetProgramDebugHost(),
  programDebugState: (id: string) => api().GetProgramDebugState(id),
  programDebugGrant: (id: string, grant: ProgramDebugGrant) => api().SetProgramDebugGrant(id, grant),
  programDebugStart: (options: ProgramDebugStart) => api().StartProgramDebug(options),
  programDebugTakeover: (control: ProgramDebugControl, owner: string) => api().TakeoverProgramDebug(control, owner),
  // Continue/step/pause waits for the stop and returns its StopInfo; async returns reason "pending",
  // an expired wait returns "timeout" with the target still running. A stop action needs the caller's
  // choice. The reason is what Core then did: "terminated" (terminateDebuggee true), "detached" (false:
  // Core asked the adapter to leave the program running, but under lldb-dap the program can still end,
  // DEBUG-DETACH-001), or "killed" when the adapter missed the disconnect and Core killed it.
  programDebugControlWait: (control: ProgramDebugControl, timeoutSec: number, async: boolean, terminateDebuggee: boolean) =>
    api().ControlAndWaitProgramDebug(control, timeoutSec, async, terminateDebuggee),
  programDebugStop: (control: ProgramDebugControl, terminateDebuggee: boolean) => api().StopProgramDebug(control, terminateDebuggee),
  programDebugBreakpoints: (control: ProgramDebugControl, path: string, points: ProgramBreakpoint[]) => api().SetProgramBreakpoints(control, path, points),
  programDebugExceptionFilters: (control: ProgramDebugControl, filters: string[]) => api().SetProgramExceptionBreakpoints(control, filters),
  programDebugInspect: (control: ProgramDebugControl, kind: string, reference: number, start = 0, count = 20) => api().InspectProgramDebug(control, kind, reference, start, count),
  programDebugEvaluate: (control: ProgramDebugControl, frame: number, expression: string, sideEffects: boolean) => api().EvaluateProgramDebug(control, frame, expression, sideEffects),
  // DESK-W3 Program DAP
  /** Settings → Debugging: the daemon's preference, against the revision shown; a view re-reading the host after it sees the change. */
  setDaemonProgramDebugDiscovery: async (on: boolean, expectedRevision: string) => {
    const host = await api().SetDaemonProgramDebugDiscovery(on, expectedRevision);
    noteDiscoveryChanged();
    return host;
  },
  readProgramDebugOutput: (control: ProgramDebugControl, offset: string) => api().ReadProgramDebugOutput(control, offset),
  state: () => api().GetState(),
  health: () => api().GetHealth(),
  // Core builds a project's debugger when the project opens: the open is counted for the views that
  // show what it was built with (module-4-debug DESIGN §3.1).
  pickWorkspace: async () => {
    const state = await api().PickWorkspace();
    noteProjectOpened();
    return state;
  },
  openWorkspace: async (path: string) => {
    const state = await api().OpenWorkspace(path);
    noteProjectOpened();
    return state;
  },
  /** The folder of conversations that belong to no project; Desktop owns it and creates it on first use. */
  noProjectDir: () => api().NoProjectDir(),
  /** The projects the window lists (at most 12), read again now; each arrives on `onProjectState`. */
  listProjects: (paths: string[]) => api().ListProjects(paths),
  /** The thread in front of the user, "" in the background: a run that ends elsewhere is marked unseen. */
  showThread: (sessionId: string) => api().ShowThread(sessionId),
  /** A thread's title, pin or archive state in a listed project, open or not. The list arrives again after it. */
  updateListedSession: (path: string, sessionId: string, patch: SessionUIPatch) => api().UpdateListedSession(path, sessionId, patch),
  stopListedSession: (path: string, sessionId: string) => api().StopListedSession(path, sessionId),
  /** Approves `gates[sessionId]` of a listed project's state and lets the run go on; rejects when nothing was approved. */
  approveListedGate: (path: string, sessionId: string, gateId: string) => api().ApproveListedGate(path, sessionId, gateId),
  configureIsland: (config: IslandConfig) => api().ConfigureIsland(config),
  /** The recent-project paths that are no longer a directory on this Mac. */
  missingDirectories: (paths: string[]) => api().MissingDirectories(paths),
  listSessions: (limit = 100, pageToken = "") => api().ListSessions(limit, pageToken),
  confirmSessionMembership: (generation: number, sessionIds: string[]) => api().ConfirmSessionMembership(generation, sessionIds),
  recoveryChildCapabilityStatus: (generation: number) => api().RecoveryChildCapabilityStatus(generation),
  recoveryChildPlan: (generation: number, parentId: string, cursor = "") => api().RecoveryChildPlan(generation, parentId, cursor),
  recoveryChildEffects: (generation: number, subject: RecoverySubject, cursor = "") => api().RecoveryChildEffects(generation, { ...subject, cursor }),
  recoveryChildInspections: (generation: number, subject: RecoverySubject, cursor = "") => api().RecoveryChildInspections(generation, { ...subject, cursor }),
  recoveryChildInspection: (generation: number, subject: RecoverySubject, recordId: string) => api().RecoveryChildInspection(generation, { ...subject, recordId }),
  recoveryChildReadObservation: (generation: number, subject: RecoverySubject, requestId: string, toolCallId: string) =>
    api().RecoveryChildReadObservation(generation, { ...subject, requestId, toolCallId }),
  recoveryChildDecision: (generation: number, parentId: string, childId: string, ref: RecoveryCommandRef) =>
    api().RecoveryChildDecision(generation, parentId, childId, ref),
  recoveryChildInspectCommand: (generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest) => api().RecoveryChildInspectCommand(generation, ref, req),
  recoveryChildReviewCommand: (generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest) => api().RecoveryChildReviewCommand(generation, ref, req),
  recoveryChildReconcileCommand: (generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest) => api().RecoveryChildReconcileCommand(generation, ref, req),
  recoveryChildAuthorizeCommand: (generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest) => api().RecoveryChildAuthorizeCommand(generation, ref, req),
  recoveryChildRecoverCommand: (generation: number, ref: RecoveryCommandRef, req: RecoveryWriteRequest) => api().RecoveryChildRecoverCommand(generation, ref, req),
  getSession: (sessionId: string) => api().GetSession(sessionId),
  updateSessionUI: (sessionId: string, patch: SessionUIPatch) => api().UpdateSessionUI(sessionId, patch),
  createSession: (goal: string) => api().CreateSession(goal),
  createSessionWithRuntime: (goal: string, paths: string[], runtimeKind: string, base = "HEAD") => api().CreateSessionWithRuntime(goal, paths, runtimeKind, base),
  createHarnessSession: (goal: string, paths: string[], runtimeKind: string, base: string, harness: string, generation: number) => api().CreateHarnessSession(goal, paths, runtimeKind, base, harness, generation),
  listHarnesses: (generation: number) => api().ListHarnesses(generation),
  harnessCatalog: (refresh: "" | "stale" | "all", generation: number) => api().HarnessCatalog(refresh, generation),
  probeHarness: (sessionId: string, harness: string, settings: HarnessSetting[], generation: number) => api().DiscoverHarness(sessionId, harness, settings, generation),
  harnessState: (sessionId: string) => api().HarnessState(sessionId),
  answerHarnessPermission: (sessionId: string, runId: string, permissionId: string, optionId: string) => api().AnswerHarnessPermission(sessionId, runId, permissionId, optionId),
  sessionRuntime: (sessionId: string) => api().GetSessionRuntime(sessionId),
  inspectSessionWorktree: (sessionId: string) => api().InspectSessionWorktree(sessionId),
  listWorktreeVault: (generation: number) => api().ListWorktreeVault(generation),
  inspectWorktreeVault: (generation: number, id: string) => api().InspectWorktreeVault(generation, id),
  removeSessionWorktree: (sessionId: string, cleanup: WorktreeCleanup = {}) => api().RemoveSessionWorktree(sessionId, cleanup),
  deleteSession: (sessionId: string, cleanup: WorktreeCleanup = {}) => api().DeleteSession(sessionId, cleanup),
  worktreeConflicts: () => api().WorktreeConflicts(),
  worktreeHandoffPlan: (sessionId: string) => api().WorktreeHandoffPlan(sessionId),
  applySessionWorktree: (sessionId: string) => api().ApplySessionWorktree(sessionId),
  verifyAndApplySessionWorktree: (generation: number, ref: RecoveryCommandRef, req: WorktreeVerifyApplyRequest) =>
    api().VerifyAndApplySessionWorktree(generation, ref, req),
  deliveryAccess: (generation: number) => api().DeliveryAccess(generation),
  pendingWorktreeApply: (generation: number) => api().PendingWorktreeApply(generation),
  dispatchHolds: (generation: number, req: DispatchHoldQuery) =>
    api().DispatchHolds(generation, req),
  resolveDispatchHold: (generation: number, ref: RecoveryCommandRef, req: DispatchHoldResolution) =>
    api().ResolveDispatchHold(generation, ref, req),
  respawnDriftedHubTask: (generation: number, ref: RecoveryCommandRef, req: HubRespawnDriftedRequest) =>
    api().RespawnDriftedHubTask(generation, ref, req),
  resolveWorktreeApply: (generation: number, ref: RecoveryCommandRef, req: WorktreeApplyResolution) =>
    api().ResolveWorktreeApply(generation, ref, req),
  pickContextFiles: () => api().PickContextFiles(),
  pickContextDirectory: () => api().PickContextDirectory(),
  messagePage: (sessionId: string, beforeSeq = -1, limit = 100) => api().MessagePage(sessionId, beforeSeq, limit),
  discoverProviderModels: (scope: ProviderCatalogScope, providerId: string) => api().DiscoverProviderModels(scope, providerId),
  testProviderConnection: (scope: ProviderCatalogScope, providerId: string, draftApiKey: string) =>
    api().TestProviderConnection(scope, providerId, draftApiKey),
  configState: () => api().GetConfigState(),
  trustWorkspace: (globalDigest: string, generation: number) => api().TrustWorkspace(globalDigest, generation),
  saveConcurrency: (globalDigest: string, limits: AgentConcurrency) => api().SaveConcurrency(globalDigest, limits),
  providerCatalogScope: (scope: ProviderCatalogScope) => api().GetProviderCatalogScope(scope),
  // Core owns the reasoning vocabulary: the model form's format options and effort levels come from
  // these two calls, never from a list in TypeScript.
  reasoningFormats: (pkg: string) => api().GetReasoningFormats(pkg),
  reasoningEfforts: (pkg: string) => api().GetReasoningEfforts(pkg),
  effectivePrompt: (req: EffectivePromptRequest) => api().GetEffectivePrompt(req),
  providerCredentialStatus: (scope: ProviderCatalogScope, providerId: string) => api().GetProviderCredentialStatus(scope, providerId),
  saveProviderCredential: (scope: ProviderCatalogScope, providerId: string, apiKey: string) => api().SaveProviderCredential(scope, providerId, apiKey),
  removeProviderCredential: (scope: ProviderCatalogScope, providerId: string) => api().RemoveProviderCredential(scope, providerId),
  saveProviderCatalogScope: (scope: ProviderCatalogScope, doc: ProviderCatalogDocument) => api().SaveProviderCatalogScope(scope, doc),
  startAgent: (sessionId: string, config: AgentConfig) => api().StartAgent(sessionId, config),
  continueAgent: (sessionId: string, content: string, config: AgentConfig) => api().ContinueAgent(sessionId, content, config),
  startProposedTask: (parentSessionId: string, taskId: string) => api().StartProposedTask(parentSessionId, taskId),
  cancelSubtree: (sessionId: string) => api().CancelSubtree(sessionId),
  workflowSummary: (sessionId: string) => api().GetWorkflowSummary(sessionId),
  approveWorkflowGate: (sessionId: string, gateId: string, shown: WorkflowSummary) => api().ApproveWorkflowGate(sessionId, gateId, shown),
  taskState: (sessionId: string) => api().GetTaskState(sessionId),
  setTaskBrief: (sessionId: string, brief: string) => api().SetTaskBrief(sessionId, brief),
  editTaskReference: (sessionId: string, edit: TaskReferenceEdit) => api().EditTaskReference(sessionId, edit),
  editTaskNote: (sessionId: string, edit: TaskNoteEdit) => api().EditTaskNote(sessionId, edit),
  threadNotes: (sessionId: string) => api().ThreadNotes(sessionId),
  resolveThread: (sessionId: string, state: TaskResolutionState) => api().ResolveThread(sessionId, state),
  resetContext: (sessionId: string) => api().ResetContext(sessionId),
  sessionChecks: (sessionId: string) => api().GetSessionChecks(sessionId),
  checkResults: (sessionId: string, beforeSeq = -1, limit = 20) => api().GetCheckResults(sessionId, beforeSeq, limit),
  checkArtifact: (sessionId: string, hash: string) => api().GetCheckArtifact(sessionId, hash),
  acceptCheck: (sessionId: string, checkId: string, target: CheckAcceptanceTarget) => api().AcceptCheck(sessionId, checkId, target),
  searchText: (query: string, path = "", limit = 200) => api().SearchText(query, path, limit),
  sessionSearchText: (sessionId: string, query: string, path = "", limit = 200) => api().SessionSearchText(sessionId, query, path, limit),
  findFiles: (pattern: string, path = "", limit = 200) => api().FindFiles(pattern, path, limit),
  sessionFindFiles: (sessionId: string, pattern: string, path = "", limit = 200) => api().SessionFindFiles(sessionId, pattern, path, limit),
  listDir: (path = "") => api().ListDir(path),
  sessionListDir: (sessionId: string, path = "") => api().SessionListDir(sessionId, path),
  readWorkspaceFile: (path: string) => api().ReadWorkspaceFile(path),
  sessionReadWorkspaceFile: (sessionId: string, path: string) => api().SessionReadWorkspaceFile(sessionId, path),
  revealInFinder: (path: string) => api().RevealInFinder(path),
  sessionRevealInFinder: (sessionId: string, path: string) => api().SessionRevealInFinder(sessionId, path),
  terminalStart: (cwd: string, cols: number, rows: number) => api().TerminalStart(cwd, cols, rows),
  /** A shell at the root of the session's checkout; Core names the directory, the page never does. */
  sessionTerminalStart: (sessionId: string, cols: number, rows: number) => api().SessionTerminalStart(sessionId, cols, rows),
  terminalWrite: (id: string, data: string) => api().TerminalWrite(id, data),
  terminalResize: (id: string, cols: number, rows: number) => api().TerminalResize(id, cols, rows),
  terminalClose: (id: string) => api().TerminalClose(id),
  gitHistory: (sessionId: string, ref: string, limit: number) => api().GitHistory(sessionId, ref, limit),
  gitCommitDetail: (sessionId: string, hash: string) => api().GitCommitDetail(sessionId, hash),
  gitStatus: () => api().GitStatus(),
  sessionGitStatus: (sessionId: string) => api().SessionGitStatus(sessionId),
  gitDiff: (path = "", staged = false) => api().GitDiff(path, staged),
  sessionGitDiff: (sessionId: string, path = "", staged = false) => api().SessionGitDiff(sessionId, path, staged),
  gitStage: (path: string) => api().GitStage(path),
  sessionGitStage: (sessionId: string, path: string) => api().SessionGitStage(sessionId, path),
  gitUnstage: (path: string) => api().GitUnstage(path),
  sessionGitUnstage: (sessionId: string, path: string) => api().SessionGitUnstage(sessionId, path),
  gitRevert: (path: string) => api().GitRevert(path),
  sessionGitRevert: (sessionId: string, path: string) => api().SessionGitRevert(sessionId, path),
  gitCommit: (message: string) => api().GitCommit(message),
  sessionGitCommit: (sessionId: string, message: string) => api().SessionGitCommit(sessionId, message),
  gitPush: () => api().GitPush(),
  sessionGitPush: (sessionId: string) => api().SessionGitPush(sessionId),
  runShell: (sessionId: string, command: string) => api().RunShell(sessionId, command),
  startLSP: (sessionId: string, config: LSPConfig) => api().StartLSP(sessionId, config),
  stopLSP: (sessionId: string) => api().StopLSP(sessionId),
  lspStatus: (sessionId: string) => api().GetLSPStatus(sessionId),
  // DESK-W3 LSP
  lspDiagnosticsStatus: (sessionId: string, path: string, language: string, syncDisk: boolean) =>
    api().GetLSPDiagnosticsStatus(sessionId, path, language, syncDisk),
  mcpConfigsScope: (scope: MCPConfigScope) => api().GetMCPConfigsScope(scope),
  saveMCPConfigScope: (scope: MCPConfigScope, config: MCPConfig) => api().SaveMCPConfigScope(scope, config),
  deleteMCPConfigScope: (scope: MCPConfigScope, id: string) => api().DeleteMCPConfigScope(scope, id),
  startMCP: (sessionId: string, serverId: string) => api().StartMCP(sessionId, serverId),
  stopMCP: (sessionId: string, serverId: string) => api().StopMCP(sessionId, serverId),
  mcpStatuses: (sessionId: string) => api().GetMCPStatuses(sessionId),
  mcpTools: (sessionId: string) => api().GetMCPTools(sessionId),
  refreshMCPTools: (sessionId: string, serverId: string) => api().RefreshMCPTools(sessionId, serverId),
  skills: (scope: SkillScope) => api().GetSkills(scope),
  skillContent: (identity: SkillContentIdentity) => api().GetSkillContent(identity),
  saveSkill: (scope: SkillScope, id: string, content: string) => api().SaveSkill(scope, id, content),
  deleteSkill: (scope: SkillScope, id: string) => api().DeleteSkill(scope, id),
  setSkillEnabled: (scope: SkillScope, id: string, enabled: boolean) => api().SetSkillEnabled(scope, id, enabled),
  toolPermissions: () => api().GetToolPermissions(),
  saveToolPermissions: (value: ToolPermissions) => api().SaveToolPermissions(value),
  agents: () => api().GetAgents(),
  agentPresets: () => api().GetAgentPresets(),
  // Session import (ADR-0012): list, preview and import always read the source's default
  // directory, so the UI never chooses one.
  importSources: () => api().ImportSources(),
  importSessions: (source: string, opts: ImportListOptions = {}) => api().ListImportSessions(source, opts),
  previewImport: (source: string, path: string) => api().PreviewImport(source, path),
  importSession: (source: string, path: string) => api().ImportSession(source, path),
  plugins: () => api().Plugins(),
  setPluginEnabled: (id: string, enabled: boolean) => api().SetPluginEnabled(id, enabled),
  // DESK-W3 Plugins
  pluginDeclarativeCatalog: () => api().PluginDeclarativeCatalog(),
  pluginDeclarativeData: (target: PluginContributionTarget, cursor: string) => api().PluginDeclarativeData(target, cursor),
  pluginDeclarativeAction: (target: PluginContributionTarget, params: Record<string, string>) => api().PluginDeclarativeAction(target, params),
  /** The versions compiled into this binary; no workspace needed. */
  buildInfo: () => api().GetBuildInfo(),
  updateState: () => api().GetUpdateState(),
  updateAction: (action: UpdateAction) => api().UpdateAction(action),
  saveAgent: (globalDigest: string, agent: AgentEntry) => api().SaveAgent(globalDigest, agent),
  deleteAgent: (globalDigest: string, id: string) => api().DeleteAgent(globalDigest, id),
  subagentTree: (parentSessionId: string) => api().GetSubagentTree(parentSessionId),
  sessionCheckpoints: (sessionId: string, limit = 20) => api().GetSessionCheckpoints(sessionId, limit),
  // Execution notebooks: Core owns the document, its version and the kernels; every call below is a
  // pass-through. Running a notebook blocks until its cells finish, so the UI shows progress from
  // Core's execution_notebook events and Cancel interrupts from another call.
  executionNotebooks: (sessionId: string) => api().ExecutionNotebooks(sessionId),
  executionNotebook: (sessionId: string, ref: string) => api().ExecutionNotebook(sessionId, ref),
  executionRuntimes: () => api().ExecutionRuntimes(),
  executionKernels: (sessionId: string) => api().ExecutionKernels(sessionId),
  executionNotebookRuns: (sessionId: string) => api().ExecutionNotebookRuns(sessionId),
  createExecutionNotebook: (sessionId: string, title: string, language: string) => api().CreateExecutionNotebook(sessionId, title, language),
  deleteExecutionNotebook: (sessionId: string, ref: string) => api().DeleteExecutionNotebook(sessionId, ref),
  addExecutionCell: (sessionId: string, ref: string, cell: NotebookCell, index: number, expectedVersion: number) =>
    api().AddExecutionCell(sessionId, ref, cell, index, expectedVersion),
  updateExecutionCell: (sessionId: string, ref: string, cell: NotebookCell, expectedVersion: number) =>
    api().UpdateExecutionCell(sessionId, ref, cell, expectedVersion),
  deleteExecutionCell: (sessionId: string, ref: string, cellId: string, expectedVersion: number) =>
    api().DeleteExecutionCell(sessionId, ref, cellId, expectedVersion),
  moveExecutionCell: (sessionId: string, ref: string, cellId: string, index: number, expectedVersion: number) =>
    api().MoveExecutionCell(sessionId, ref, cellId, index, expectedVersion),
  runExecutionCell: (sessionId: string, ref: string, cellId: string) => api().RunExecutionCell(sessionId, ref, cellId),
  runExecutionNotebook: (sessionId: string, ref: string, replay: boolean) => api().RunExecutionNotebook(sessionId, ref, replay),
  interruptExecutionNotebook: (sessionId: string, ref: string) => api().InterruptExecutionNotebook(sessionId, ref),
  resetExecutionKernel: (sessionId: string, language: string) => api().ResetExecutionKernel(sessionId, language),
  closeExecutionKernel: (sessionId: string, language: string) => api().CloseExecutionKernel(sessionId, language),
  executionArtifact: (sessionId: string, evalSessionId: string, artifactId: string) =>
    api().ExecutionArtifact(sessionId, evalSessionId, artifactId),
  storedExecutionArtifact: (sessionId: string, artifactId: string) =>
    api().StoredExecutionArtifact(sessionId, artifactId),
  evalConfig: () => api().GetEvalConfig(),
  // Persistent kernels: Core owns the worker, its budget and its enforcement facts.
  evalKernels: (sessionId: string) => api().EvalKernels(sessionId),
  createEvalKernel: (sessionId: string, runtimeId: string) => api().CreateEvalKernel(sessionId, runtimeId),
  executeEvalKernel: (sessionId: string, kernelId: string, code: string, inputs: EvalKernelInput[], generation: number) => api().ExecuteEvalKernel(sessionId, kernelId, code, inputs, generation),
  inspectEvalKernel: (sessionId: string, kernelId: string, names: string[], limit: number) => api().InspectEvalKernel(sessionId, kernelId, names, limit),
  restartEvalKernel: (sessionId: string, kernelId: string) => api().RestartEvalKernel(sessionId, kernelId),
  resetEvalKernel: (sessionId: string, kernelId: string) => api().ResetEvalKernel(sessionId, kernelId),
  interruptEvalKernel: (sessionId: string, kernelId: string, requestId: string, generation: number) => api().InterruptEvalKernel(sessionId, kernelId, requestId, generation),
  closeEvalKernel: (sessionId: string, kernelId: string) => api().CloseEvalKernel(sessionId, kernelId),
  // Editing: live leases, a file's revision and the diff of a committed change.
  writeLeases: () => api().WriteLeases(),
  releaseWriteLease: (request: ReleaseWriteLeaseRequest) => api().ReleaseWriteLease(request),
  fileRevision: (path: string) => api().GetFileRevision(path),
  editDiff: (path: string, beforeRev: string, afterRev: string) => api().GetEditDiff(path, beforeRev, afterRev),
  pickNotebookFile: () => api().PickNotebookFile(),
  pickNotebookExportPath: (defaultName: string) => api().PickNotebookExportPath(defaultName),
  importExecutionNotebook: (sessionId: string, title: string, path: string) => api().ImportExecutionNotebook(sessionId, title, path),
  exportExecutionNotebook: (sessionId: string, ref: string, path: string) => api().ExportExecutionNotebook(sessionId, ref, path),
  titleBarDoubleClick: () => api().TitleBarDoubleClick(),
  /** Rebuilds the native menu bar in the app language; true when a native menu is installed. */
  setMenuLocale: (locale: string) => api().SetMenuLocale(locale),
  hideWindow: () => api().HideWindow(),
  // DESK-W3 daemon (DT-08): one drain per explicit user action, with that action's own command id.
  daemonStatus: () => api().GetDaemonStatus(),
  drainDaemon: (action: DaemonDrainAction, confirm: boolean, commandId: string) => api().DrainDaemon(action, confirm, commandId),
  // DESK-W3: the daemon session's MCP records (null in the Embedded session) and its managed terminals.
  mcpConfigScopeView: (scope: MCPConfigScope) => api().MCPConfigScopeView(scope),
  applyMCPConfigChange: (change: DaemonMCPChange) => api().ApplyMCPConfigChange(change),
  managedTerminals: () => api().ListManagedTerminals(),
  attachManagedTerminal: (id: string, observer: string, offset: string, generation: number) =>
    api().AttachManagedTerminal(id, observer, offset, generation),
  detachManagedTerminal: (id: string, observer: string) => api().DetachManagedTerminal(id, observer),
};

export function hasDesktopUpdater(): boolean {
  const app = window.go?.main?.App;
  return typeof app?.GetUpdateState === "function" && typeof app.UpdateAction === "function" && typeof window.runtime?.EventsOn === "function";
}

export function onDesktopUpdate(callback: (state: UpdateState) => void): () => void {
  return subscribe("desktop:update", callback);
}

/** The native window's background, shown wherever the webview has not painted (launch, live resize). */
export function setWindowBackground(r: number, g: number, b: number): void {
  window.runtime?.WindowSetBackgroundColour?.(r, g, b, 255);
}

/** The item id the native menu bar sends (menu.go): an `id` of workbench/contributions/native-menu.json. */
export type MenuCommand = string;

export function onMenuCommand(callback: (command: MenuCommand) => void): () => void {
  const eventsOn = window.runtime?.EventsOn;
  if (!eventsOn) return () => undefined;
  const cancel = eventsOn("menu:command", (...args: unknown[]) => callback(String(args[0])));
  return typeof cancel === "function" ? (cancel as () => void) : () => undefined;
}

export function onRuntimeEvent(callback: (event: RuntimeEvent) => void): () => void {
  const eventsOn = window.runtime?.EventsOn;
  if (!eventsOn) {
    return () => undefined;
  }
  const maybeCancel = eventsOn("runtime:event", (...args: unknown[]) => {
    const event = (args.length === 1 ? args[0] : args) as RuntimeEvent;
    callback(event);
  });
  if (typeof maybeCancel === "function") {
    return maybeCancel as () => void;
  }
  return () => window.runtime?.EventsOff?.("runtime:event");
}

/**
 * Hub notices: the root's live events with the cursor to resume from, and the gap Core reported when its
 * bounded buffer dropped deliveries (the backend already read the durable range again).
 */
export function onHubEvent(callback: (notice: HubEventNotice) => void): () => void {
  return subscribe("hub:event", callback);
}

/**
 * A change of the answer a watched thread's run is writing. Display only: it is never stored or sent
 * back. "stored" says the answer is transcript row `seq` now, "reset" that it was withdrawn, "closed"
 * that the stream ended.
 */
export function onReply(callback: (notice: ReplyNotice) => void): () => void {
  return subscribe("session:reply", callback);
}

/** The threads and runs of a listed project, whenever they changed. */
export function onProjectState(callback: (state: ProjectState) => void): () => void {
  return subscribe("project:state", callback);
}

/** The window is already in front. Only a thread supplies a nonempty path and sessionId. */
export type IslandOpenTarget = { path: string; sessionId: string; action?: "new" | "update" };

export function onIslandOpen(callback: (target: IslandOpenTarget) => void): () => void {
  return subscribe("island:open", callback);
}

/**
 * Terminal output and exit notices from the pty (terminal.go). Data is base64 because pty bytes
 * are not always valid UTF-8.
 */
export type TerminalOutput = { id: string; data: string };
export type TerminalExit = { id: string; code: number };

function subscribe<T>(name: string, callback: (payload: T) => void): () => void {
  const eventsOn = window.runtime?.EventsOn;
  if (!eventsOn) return () => undefined;
  const maybeCancel = eventsOn(name, (...args: unknown[]) => {
    callback((args.length === 1 ? args[0] : args) as T);
  });
  if (typeof maybeCancel === "function") return maybeCancel as () => void;
  return () => window.runtime?.EventsOff?.(name);
}

export function onTerminalOutput(callback: (event: TerminalOutput) => void): () => void {
  return subscribe("terminal:output", callback);
}

export function onTerminalExit(callback: (event: TerminalExit) => void): () => void {
  return subscribe("terminal:exit", callback);
}

// DESK-W3 Terminal
export type ManagedTerminal = { id: string; sessionId?: string; cwdKind: string; cols: number; rows: number };

export function onManagedTerminalOutput(callback: (event: TerminalOutput & {
  observer?: string;
  nextOffset?: string;
  outputGap?: boolean;
  error?: string;
}) => void): () => void {
  return subscribe("terminal:output", callback);
}

export function onManagedTerminalExit(callback: (event: TerminalExit & { observer?: string }) => void): () => void {
  return subscribe("terminal:exit", callback);
}

/**
 * True inside the macOS Wails window, whose native traffic lights float over the web toolbar
 * (main.go TitleBarHiddenInset). Wails loads its runtime script before the app module, so this
 * is synchronous; a plain browser has no `window.runtime`.
 */
export function isNativeMacWindow(): boolean {
  return typeof window !== "undefined" && Boolean(window.runtime) && /^Mac/.test(navigator.platform);
}

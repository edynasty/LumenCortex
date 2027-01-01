/*
 * One conversation as a composer shows it (docs/desktop-2.0/module-3-ide/DESIGN.md §3.4): an open
 * thread or a new conversation, with its Core data (messages, workflow, subagents, checkpoints), its
 * composer (draft, attachments, environment, agent, model, effort) and its actions. The Agents
 * workspace and the IDE's Agent panel each hold one. Both read the same Core session, share the
 * window's drafts, agent catalog and permission, and keep their own agent, model and attachments, so
 * each composer sends what it shows.
 */
import { useCallback, useMemo, useState, type Dispatch, type SetStateAction } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { AppNotice } from "../NoticeToast";
import { sessionRuntime } from "../../lib/session-runtime";
import { useUpdateBlocksRuns } from "../../lib/desktop-update";
import { useResolvedRuntime } from "./useResolvedRuntime";
import { sessionUI } from "../../lib/session-ui";
import type { AgentPolicy, ConfigState, RuntimeKind, Session, SessionRuntimeView, WorkspaceState } from "../../types";
import { buildAgentConfig } from "../agent-config";
import type { AgentCatalogController } from "./useAgentCatalog";
import { useAgentActions } from "./useAgentActions";
import { useComposerAgents } from "./useComposerAgents";
import { useComposerDraft, type ComposerDrafts } from "./useComposerDraft";
import { useComposerModelControls } from "./useComposerModelControls";
import { useContextAttachments } from "./useContextAttachments";
import { quoteStatus, quoteTargetOf, useEditorSelectionQuotes, type ComposerQuotes, type EditorSelectionQuote } from "./useEditorSelectionQuotes";
import { useSessionRuntimeState } from "./useSessionRuntimeState";
import { useHarness } from "./useHarness";
import { readWorkspace } from "./useWorkspaceController";

type Options = {
  /** The thread shown, or "" for a new conversation. */
  sessionId: string;
  /** Where a new conversation's unsent text is kept; a thread's is kept under its id. */
  newDraftKey: string;
  workspace: string;
  workspaceGeneration?: number;
  workspaceOpening?: boolean;
  noProject?: boolean;
  sessions: Session[];
  activeRunIds: ReadonlySet<string>;
  activeRuns?: WorkspaceState["activeRuns"];
  config: ConfigState;
  catalog: AgentCatalogController;
  drafts: ComposerDrafts;
  /** The window's ⌘L quotes, keyed by thread id or new conversation target (CP-F03). */
  quoteStore: ComposerQuotes;
  /** The window's permission and remembered model (useComposerPreferences). */
  policy: AgentPolicy;
  preferredModel?: string;
  rememberModel: (ref: string) => void;
  maxSteps: number;
  labels: AppCopy;
  /** Whether an action of this composer is in flight. */
  busy: boolean;
  setBusy: Dispatch<SetStateAction<boolean>>;
  setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>;
  setError: Dispatch<SetStateAction<string>>;
  /** A window notice: what a Stop could not do that is not a failure (a run held by another process). */
  onNotice: (notice: AppNotice) => void;
  /** A new conversation has become a thread: show it here. */
  onCreated: (sessionId: string) => void;
  /** Review feedback went to the thread: show its conversation. */
  onReviewSent: (sessionId: string) => void;
};

export function useConversation(options: Options) {
  const { sessionId, workspace, workspaceGeneration = 0, workspaceOpening = false, sessions, config, catalog, labels, setBusy, setWorkspaceState, setError } = options;
  const session = useMemo(() => (sessionId ? sessions.find((item) => item.id === sessionId) : undefined), [sessionId, sessions]);
  const running = sessionId ? options.activeRunIds.has(sessionId) : false;
  const updating = useUpdateBlocksRuns();
  // Keep Stop available while the updater waits for active work to finish.
  const busy = options.busy || workspaceOpening || (updating && !running);
  const harness = useHarness(workspace, workspaceGeneration, sessionId, session, running, config.trusted, workspaceOpening,
    `${config.globalDigest}\0${config.workspaceDigest ?? ""}`);
  const activeRunId = running ? options.activeRuns?.find((run) => run.sessionId === sessionId)?.runId : undefined;
  const resolvedRuntime = useResolvedRuntime(session);
  const runtime = useMemo<SessionRuntimeView>(
    () => (session ? sessionRuntime(session, workspace, resolvedRuntime) : { kind: "local", path: workspace }),
    [session, workspace, resolvedRuntime],
  );

  const draftKey = sessionId || options.newDraftKey;
  const [goal, setGoal] = useComposerDraft(options.drafts, workspace, sessionId, options.newDraftKey);
  const attachments = useContextAttachments({ workspace, workspaceGeneration, sessionId, setError });
  const quotes = useEditorSelectionQuotes(options.quoteStore, draftKey);
  const [chosenRuntime, setRuntimeKind] = useState<RuntimeKind>("local");
  const runtimeKind = options.noProject ? "local" : chosenRuntime;
  // Where this composer's quotes would go; re-read at send time by the actions (CP-F03).
  const quoteTarget = useMemo(
    () => quoteTargetOf({ workspace, session, runtime: session ? runtime : undefined, runtimeKind, draftKey }, labels),
    [workspace, session, runtime, runtimeKind, draftKey, labels],
  );
  const data = useSessionRuntimeState({
    selectedSessionId: session ? sessionId : "",
    external: harness.external,
    workspace,
    workspaceGeneration,
    setWorkspaceState,
    setError,
  });
  const { agent, modelRef, selectModel, resetModelChoice, agentModelRef } = useComposerAgents({
    catalog, config, session, sessionId, preferred: options.preferredModel,
  });
  const selectNative = useCallback((ref: string) => selectModel(ref, harness.external && !harness.pinned),
    [selectModel, harness.external, harness.pinned]);
  const models = useComposerModelControls({ config, session, labels, selectModel: selectNative, modelRef, onModelChosen: options.rememberModel });
  // The choice can change the price of this request. Never carry it into another
  // composer, model, workspace or conversation, nor send it to an ACP peer.
  const model = config.models.find((item) => item.ref === modelRef);
  const target = useMemo(() => ({}), [workspaceGeneration, workspace, sessionId, agent.agentId, agent.selected?.digest,
    modelRef, model?.modelID, model?.supportsFast, config.globalDigest, config.workspaceDigest, harness.id]);
  const [tier, setTier] = useState<{ target: object; value: "priority" | "none" }>();
  const supportsFast = !harness.external && model?.supportsFast === true;
  const serviceTier = supportsFast && tier?.target === target ? tier.value : undefined;
  const fast = supportsFast ? {
    enabled: (serviceTier ?? (agent.selected?.serviceTier || model.serviceTier)) === "priority",
    toggle: (enabled: boolean) => setTier({ target, value: enabled ? "priority" : "none" }),
  } : undefined;

  const harnessBlocked = harness.ready ? undefined : harness.status === "untrusted" ? labels.harnessTrust
    : harness.status === "resume_unsupported" ? labels.harnessResumeUnsupported : labels.harnessUnavailable;
  const actions = useAgentActions({
    selectedSessionId: sessionId,
    currentSession: session,
    running,
    busy,
    workspace,
    workspaceGeneration,
    workspaceOpening,
    goal,
    contextPaths: attachments.paths,
    contextLabel: labels.followUpContext,
    quotes: quotes.quotes,
    quoteTarget,
    quoteCopy: {
      header: labels.quoteHeader, source: labels.quoteSource, sourceDiff: labels.quoteSourceDiff, truncated: labels.quoteTruncated,
      otherCheckout: labels.quoteOtherCheckout, blocked: labels.quoteBlocked,
    },
    clearQuotes: quotes.clear,
    runtimeKind,
    // The turn names the agent and carries the user's grant; a child keeps Core's pin, so none is sent.
    harnessBlocked,
    harnessMismatch: labels.harnessUnavailable,
    harnessStartHint: labels.harnessStartHint,
    onHarnessSubmitted: harness.external ? harness.submitted : undefined,
    getAgentConfig: () => harness.external ? { harness: harness.id, harnessSettings: harness.settings }
      : { ...buildAgentConfig(agentModelRef(), options.policy, options.maxSteps,
        session ? sessionUI(session).delegation : "none", agent.composerAgent.locked ? undefined : agent.agentId, models.effectiveEffort), serviceTier },
    setWorkspaceState,
    onCreated: options.onCreated,
    onReviewSent: options.onReviewSent,
    setGoal,
    clearContextPaths: attachments.clear,
    setRuntimeKind,
    setBusy,
    setError,
    stopCopy: labels,
    onNotice: options.onNotice,
    refreshCurrent: data.refreshCurrent,
    resetSessionRuntime: data.reset,
    workflowSummary: data.workflowSummary,
    replaceWorkflowSummary: data.replaceWorkflowSummary,
    worktreeProvisionFailed: labels.worktreeProvisionFailed,
    childRestartHint: labels.childRestartHint,
  });

  /**
   * Back to a clean composer (a new task, another project); the drafts stay, and so do the quotes: they
   * belong to their target like its draft, and leave with their project or thread (CP-F03).
   */
  const resetData = data.reset;
  const clearAttachments = attachments.clear;
  const resetHarness = harness.reset;
  const resetComposer = useCallback(() => {
    resetHarness();
    resetModelChoice();
    setTier(undefined);
    resetData();
    clearAttachments();
    setRuntimeKind("local");
  }, [clearAttachments, resetData, resetModelChoice, resetHarness]);

  return {
    sessionId,
    session,
    harness,
    harnessBlocked,
    activeRunId,
    workspaceGeneration,
    reconcileHarness: async () => {
      await Promise.all([readWorkspace(setWorkspaceState), data.atLatest ? data.refreshCurrent() : undefined]);
    },
    running,
    busy,
    runtime,
    goal,
    setGoal,
    contextPaths: attachments.paths,
    pickContextFiles: attachments.pickFiles,
    pickContextFolder: attachments.pickDirectory,
    removeContextPath: attachments.remove,
    /** ⌘L's editor selection quotes (DT-D12): chips in the composer, text in the sent message. */
    quotes: quotes.quotes,
    addQuote: quotes.add,
    removeQuote: quotes.remove,
    /** Where the quotes would go, and each quote's standing against it. */
    quoteTarget,
    quoteStatus: (quote: EditorSelectionQuote) => quoteStatus(quote, quoteTarget),
    /** The user confirms a quote from another checkout for the target shown now, and only that one. */
    confirmQuote: (id: string) => quotes.confirm(id, quoteTarget.id),
    runtimeKind,
    setRuntimeKind,
    /** The composer's agent chip; `selectedAgent` caps the Run pane like it caps the turn (ADR-0009). */
    agent: agent.composerAgent,
    selectedAgent: agent.selected,
    fast,
    modelRef,
    pickerModels: models.pickerModels,
    recentModelRefs: models.recentModelRefs,
    effort: models.effectiveEffort,
    effortOptions: models.effortOptions,
    selectModel: models.selectModelFromPicker,
    setEffort: models.setEffort,
    messages: data.messages,
    messagesLoaded: data.sliceStatus.messages !== "idle",
    atLatest: data.atLatest,
    loadingOlder: data.loadingOlder,
    workflowSummary: data.workflowSummary,
    subagents: data.subagents,
    subagentsIncomplete: data.subagentsIncomplete,
    checkpoints: data.checkpoints,
    refresh: data.refreshCurrent,
    loadOlder: data.loadOlder,
    jumpToLatest: data.jumpToLatest,
    loadNewest: data.loadNewest,
    handleRuntimeEvent: data.handleRuntimeEvent,
    /** Drops the loaded thread data only (its thread was deleted or archived); the composer stays. */
    resetData,
    submit: actions.submitTask,
    start: actions.startAgent,
    cancel: actions.cancelAgent,
    approveGate: actions.approveGate,
    retry: actions.retryCurrent,
    sendReviewInstruction: actions.sendReviewInstruction,
    resetComposer,
  };
}

export type Conversation = ReturnType<typeof useConversation>;

/*
 * One conversation on screen: a new conversation's composer, a thread with its composer, or the notice
 * for a thread that is gone. The Agents workspace shows it in the main pane ("page"); the IDE shows it
 * in the Agent panel ("panel", docs/desktop-2.0/module-3-ide/DESIGN.md §3.3), set for a side column.
 * Both are the same components over the same Core session.
 */
import { useEffect, useMemo, type ReactNode, type Ref } from "react";
import { NewTaskComposer } from "../components/composer/NewTaskComposer";
import { ComposerStatus } from "../components/composer/ContextMeter";
import type { ComposerCopy } from "../components/composer/Composer";
import type { SettingsPane } from "../components/settings/SettingsView";
import { ConfigNotice } from "../components/thread/ConfigNotice";
import { ModelFallbackNotice } from "../components/thread/ModelFallbackNotice";
import { threadCopy, ThreadCopyContext } from "../components/thread/thread-copy";
import { ThreadWorkspace } from "../components/thread/ThreadWorkspace";
import type { AppCopy } from "../lib/i18n/app-copy";
import { fill } from "../lib/i18n/fill";
import type { Place } from "../lib/projects";
import { isRunningElsewhere, kindLabel, sessionCause } from "../lib/session-status";
import type { AgentPolicy, ConfigState, Delegation, RuntimeEvent } from "../types";
import { agentName } from "./agent-catalog";
import type { Conversation } from "./hooks/useConversation";
import type { EditorSelectionQuote } from "./hooks/useEditorSelectionQuotes";
import { composerModelOptions, pickerPlaceholder } from "./model-selection";
import { sessionStatusLabel, threadWorkspaceLabels } from "./presentation-model";
import { ThreadTasksLayer, type ThreadTaskExtras } from "./ThreadTasksLayer";
import { HarnessContext } from "./hooks/useHarness";
import { useFollowReply } from "./hooks/useLiveReply";
import { LiveHarness } from "../components/thread/LiveHarness";
import { useWorkbenchState } from "../workbench/store/store";
import { ThreadUnavailable } from "./ThreadUnavailable";

type Props = {
  conversation: Conversation;
  variant: "page" | "panel";
  labels: AppCopy;
  place: Place;
  config: ConfigState;
  trusting: boolean;
  policy: AgentPolicy;
  /** The window's runtime events for this conversation's thread. */
  events: RuntimeEvent[];
  textareaRef: Ref<HTMLTextAreaElement>;
  /** A new conversation's heading in a project; `{project}` is its name. */
  newTitle: string;
  newSubtitle: string;
  /** Chooses the project of a new conversation; the panel's is always the IDE's. */
  newProject?: ReactNode;
  /** Between a new conversation's subtitle and its composer (the panel's recent conversations). */
  newShortcuts?: ReactNode;
  /** Under a new conversation's composer (the Agents home page's sections); null keeps it centred. */
  newSections?: ReactNode;
  onTrustWorkspace: () => void;
  onPolicyChange: (policy: AgentPolicy) => void;
  onOpenSettings: (pane: SettingsPane) => void;
  onOpenSession: (sessionId: string) => void;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
  /** Closes what shows a thread that is gone (its tab). */
  onCloseUnavailable: () => void;
  /** Opens the Inspector's checks page (the Agents page only). */
  onOpenChecks?: () => void;
  /** Shows a quote's lines in the IDE, in the checkout it was read in (CP-F09). */
  onJumpToQuote?: (quote: EditorSelectionQuote) => void;
  /** Opens the Inspector's Context page (the Agents page only), for the context whisper. */
  onOpenContext?: () => void;
  /** A thread's Changes view, and the IDE on its checkout (the Agents page only): the delivery tail's actions. */
  onOpenChanges?: (sessionId: string) => void;
  onOpenInIde?: (sessionId: string) => void;
};

export function ConversationView(props: Props) {
  const c = props.conversation;
  const wb = useWorkbenchState();
  const shown = props.variant === "page" ? wb.mode === "agents" : wb.mode === "ide" && wb.ide.chat.open;
  // The IDE and Agents keep separate pages. The other surface may have sent
  // this turn while our thread was hidden and had no event subscription.
  const liveRun = shown && c.harness.external && c.harness.canInteract ? c.activeRunId : undefined;
  const { atLatest, jumpToLatest } = c;
  useEffect(() => {
    if (liveRun && atLatest) void jumpToLatest();
  }, [liveRun, atLatest, jumpToLatest, c.workspaceGeneration]);
  const followed = shown && !c.harness.external && c.session ? c.sessionId : "";
  useFollowReply({
    sessionId: followed, generation: c.workspaceGeneration, running: c.running,
    loadedThrough: atLatest ? c.messages.at(-1)?.seq ?? -1 : undefined, loadRows: c.loadNewest,
  });
  const body = (
    <ComposerStatus.Provider value={{ session: c.session, events: props.events, configKey: props.config.globalDigest, trusted: props.config.trusted, fast: c.fast,
      messages: c.messagesLoaded && c.atLatest ? c.messages : undefined, onOpenContext: props.onOpenContext }}>
      <ThreadCopyContext.Provider value={threadCopy(props.labels)}><ConversationBody {...props} /></ThreadCopyContext.Provider>
    </ComposerStatus.Provider>
  );
  return (
    <HarnessContext.Provider value={{ ...c.harness, onTrust: () => props.onOpenSettings("workspace"), busy: c.busy }}>
      {liveRun
        ? <LiveHarness key={[props.place.path, c.workspaceGeneration, c.sessionId, liveRun].join("\0")}
          runId={liveRun} sessionId={c.sessionId} labels={props.labels} reconcile={c.reconcileHarness}>{body}</LiveHarness>
        : body}
    </HarnessContext.Provider>
  );
}

function ConversationBody({
  conversation: c,
  variant,
  labels,
  place,
  config,
  trusting,
  policy,
  events,
  textareaRef,
  newTitle,
  newSubtitle,
  newProject,
  newShortcuts,
  newSections,
  onTrustWorkspace,
  onPolicyChange,
  onOpenSettings,
  onOpenSession,
  onDelegationChange,
  onCloseUnavailable,
  onOpenChecks,
  onOpenContext,
  onOpenChanges,
  onOpenInIde,
  onJumpToQuote,
}: Props) {
  const modelPlaceholder: string = pickerPlaceholder(c.modelRef, c.pickerModels, labels);
  const threadLabels = useMemo(() => threadWorkspaceLabels(labels), [labels]);
  const composerModels = useMemo(() => composerModelOptions(c.pickerModels, labels), [c.pickerModels, labels]);
  const activeSubagents = useMemo(() => c.subagents.filter((node) => node.active), [c.subagents]);
  const current = c.session;
  // A chosen model the session is not pinned to yet is sent on the next turn; mark it pending.
  const modelPending = Boolean(current && c.modelRef !== current.modelRef);
  // The panel's new conversation has a shorter prompt of its own: the column is narrow, and the two
  // composers in one window are told apart by name.
  const composerCopy: ComposerCopy = Object.assign(
    {},
    labels,
    { noModels: modelPlaceholder },
    variant === "panel" ? { composerPlaceholder: labels.agentPanelPlaceholder } : place.loose ? { composerPlaceholder: labels.noProjectPlaceholder } : {},
  );
  const quotes = { items: c.quotes, target: c.quoteTarget, status: c.quoteStatus, onRemove: c.removeQuote, onConfirm: c.confirmQuote, onJump: onJumpToQuote };
  const configNotice = !c.harness.external && <ConfigNotice labels={labels} warnings={config.warnings} trusting={trusting} onTrust={onTrustWorkspace} />;

  // A thread tab with no thread behind it is a state of its own, not the new-conversation composer.
  if (c.sessionId && !current) return <ThreadUnavailable labels={labels} onClose={onCloseUnavailable} />;

  if (!current) {
    return (
      <NewTaskComposer
        title={place.loose ? labels.buildTitle : fill(newTitle, { project: place.name })}
        subtitle={c.harness.external ? labels.harnessSubtitle : place.loose ? labels.noProjectSubtitle : newSubtitle}
        shortcuts={newShortcuts}
        sections={newSections}
        autoFocus={variant === "page"}
        copy={composerCopy}
        place={place}
        project={newProject}
        modelRef={c.modelRef}
        models={composerModels}
        recentModelRefs={c.recentModelRefs}
        effort={c.effort}
        effortOptions={c.effortOptions}
        agent={c.agent}
        policy={policy}
        contextPaths={c.contextPaths}
        runtime={c.runtimeKind}
        notice={configNotice}
        goal={c.goal}
        busy={c.busy}
        textareaRef={textareaRef}
        onGoalChange={c.setGoal}
        onModelChange={c.selectModel}
        onEffortChange={c.setEffort}
        onPickContextFiles={c.pickContextFiles}
        onPickContextFolder={c.pickContextFolder}
        onRemoveContextPath={c.removeContextPath}
        quotes={quotes}
        onPolicyChange={onPolicyChange}
        onRuntimeChange={c.setRuntimeKind}
        onOpenSettings={onOpenSettings}
        onSubmit={c.submit}
      />
    );
  }

  // kind is detail under the durable status; only statuses that carry a cause show it.
  const cause = sessionCause(current);
  const failure = !c.running && cause?.kind && ["interrupted", "waiting_gate", "failed"].includes(current.status) ? cause.kind : "";
  const statusDetail = c.harness.external && failure === "output_limit" ? labels.harnessOutputLimit : kindLabel(labels, failure);

  const thread = (extras?: ThreadTaskExtras) => (
        <ThreadWorkspace
          key={current.id}
          {...extras}
          session={current}
          runtime={c.runtime}
          messages={c.messages}
          loaded={c.messagesLoaded}
          hasOlderMessages={c.messages.length > 0 && c.messages[0].seq > 0}
          historicalMessages={!c.atLatest}
          loadingOlderMessages={c.loadingOlder}
          running={c.running}
          activeRunId={c.activeRunId}
          statusLabel={sessionStatusLabel(labels, current.status, c.running)}
          statusDetail={statusDetail}
          runningElsewhere={isRunningElsewhere(current.status, c.running)}
          place={place}
          modelRef={c.modelRef}
          models={composerModels}
          modelPending={modelPending}
          recentModelRefs={c.recentModelRefs}
          onOpenSettings={onOpenSettings}
          effort={c.effort}
          effortOptions={c.effortOptions}
          agent={c.agent}
          policy={policy}
          onPolicyChange={onPolicyChange}
          onEffortChange={c.setEffort}
          onPickContextFiles={c.pickContextFiles}
          onPickContextFolder={c.pickContextFolder}
          onRemoveContextPath={c.removeContextPath}
          quotes={quotes}
          contextPaths={c.contextPaths}
          notice={c.harness.external ? (c.harness.needsStart && !c.running &&
            <div className="dock-notice dock-notice-line" role="status">
              <span className="dock-notice-text">{labels.harnessStartHint}</span>
              <button type="button" className="thread-inline-action is-main" disabled={c.busy || !c.harness.ready} onClick={() => void c.start()}>{labels.start}</button>
            </div>)
            : configNotice}
          runNotice={!c.harness.external && <ModelFallbackNotice events={events} sessionId={current.id} labels={labels} />}
          goal={c.goal}
          busy={c.busy}
          workflowSummary={c.workflowSummary}
          subagents={activeSubagents}
          onOpenSubagent={onOpenSession}
          events={events}
          onOpenChecks={onOpenChecks}
          onOpenContext={onOpenContext}
          onOpenChanges={onOpenChanges ? () => onOpenChanges(current.id) : undefined}
          onOpenInIde={onOpenInIde ? () => onOpenInIde(current.id) : undefined}
          textareaRef={textareaRef}
          labels={threadLabels}
          composerLabels={composerCopy}
          onGoalChange={c.setGoal}
          onModelChange={c.selectModel}
          onApproveGate={(gateId) => void c.approveGate(gateId)}
          onLoadOlderMessages={() => void c.loadOlder()}
          onJumpToLatest={() => void c.jumpToLatest()}
          onCancel={() => void c.cancel()}
          onRetry={() => void c.retry()}
          onSubmit={c.submit}
        />
  );
  if (c.harness.external) return thread();
  const threadAgent = c.agent.agents.find((entry) => entry.id === c.agent.selectedId);
  return (
    <ThreadTasksLayer
      key={current.id}
      session={current}
      events={events}
      subagents={c.subagents}
      subagentsIncomplete={c.subagentsIncomplete}
      messages={c.messages}
      running={c.running}
      busy={c.busy}
      labels={labels}
      onRefreshThread={c.refresh}
      onOpenSession={onOpenSession}
      onDelegationChange={onDelegationChange}
      delegationCeiling={threadAgent?.delegation ?? "isolated"}
      delegationCappedReason={threadAgent ? fill(labels.agentCapsControls, { agent: agentName(threadAgent, labels) }) : undefined}
    >
      {thread}
    </ThreadTasksLayer>
  );
}

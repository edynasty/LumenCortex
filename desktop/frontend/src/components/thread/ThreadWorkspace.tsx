import { CodeBlockLabelsContext, type CodeBlockLabels } from "./CodeBlock";
import { useContext, useEffect, useRef } from "react";
import { HarnessTurn, LiveHarnessContext } from "./LiveHarness";
import { harnessName, isExternal, useLiveAnswerCommitted } from "../../app/hooks/useHarness";
import type { ComponentProps, FormEvent, ReactNode, Ref } from "react";
import { isChildSession } from "../../lib/session-ui";
import type { AgentEffort, AgentPolicy, Message, RuntimeEvent, Session, SessionRuntimeView, SubagentNode, WorkflowSummary } from "../../types";
import type { ComposerAgent, ComposerCopy } from "../composer/Composer";
import type { PickerOption } from "../composer/ComposerPickers";
import type { QuoteChips } from "../composer/SelectionQuotes";
import type { SettingsPane } from "../settings/SettingsView";
import { EmptyState } from "../primitives/EmptyState";
import { LoadingState } from "../primitives/LoadingState";
import { Icon } from "../primitives/Icon";
import { ApprovalCard } from "./ApprovalCard";
import { MessageItem } from "./MessageItem";
import { useSettledThrough } from "./drawn-messages";
import type { RememberNote } from "./RememberAction";
import { ThreadIntro, type ThreadResolution } from "./ThreadIntro";
import { ThreadOutcome } from "./ThreadOutcome";
import { ThreadProgress } from "./ThreadProgress";
import { nowText, SignalChips, ThreadAttention, useContextWhisper, useJumpToAction, type SignalLabels } from "./ThreadSignals";
import { useThreadSignals } from "./useThreadSignals";
import { ThreadComposer } from "./ThreadComposer";
import { WorkGroup } from "./WorkGroup";
import { groupEntries } from "./thread-entries";

type Props = {
  session: Session;
  runtime: SessionRuntimeView;
  messages: Message[];
  hasOlderMessages: boolean;
  historicalMessages: boolean;
  loadingOlderMessages: boolean;
  running: boolean;
  statusLabel: string;
  statusDetail: string;
  runningElsewhere: boolean;
  workspaceName: string; workspacePath: string;
  modelRef: string;
  models: PickerOption[];
  modelPending?: boolean;
  recentModelRefs: string[];
  onOpenSettings: (pane: SettingsPane) => void;
  effort?: AgentEffort;
  effortOptions: string[];
  agent: ComposerAgent;
  policy: AgentPolicy;
  onPolicyChange: (policy: AgentPolicy) => void;
  onEffortChange: (effort: AgentEffort | undefined) => void;
  onPickContextFiles: () => void;
  onPickContextFolder: () => void;
  onRemoveContextPath: (path: string) => void;
  /** ⌘L's editor selection excerpts (DT-D12); only the IDE's Agent panel has any. */
  quotes?: QuoteChips;
  contextPaths: string[];
  notice?: ReactNode;
  resolution?: ThreadResolution;
  // The execution task cards (C3) and the delegation control in the composer.
  tasks?: ReactNode;
  delegationControl?: ReactNode;
  // Renders a runtime row the thread presents itself (task_result); null keeps the default row.
  renderRuntimeRow?: (message: Message) => ReactNode | null;
  onRemember?: RememberNote;
  goal: string;
  busy: boolean;
  workflowSummary?: WorkflowSummary | null;
  /** The thread's active subagents, for the progress card's quick jump (INN-05). */
  subagents: readonly SubagentNode[];
  onOpenSubagent?: (sessionId: string) => void;
  onOpenChecks?: () => void; // absent where no Inspector shows this thread's checks
  /** The Inspector's Context page on one attention item (CP-F08); absent where no Inspector shows this thread. */
  onOpenContext?: () => void;
  events: RuntimeEvent[]; // the window's events for this thread: its run's live tool and usage
  /** The thread's Changes view and the IDE on its checkout, from the delivery tail (INN-06). */
  onOpenChanges?: () => void;
  onOpenInIde?: () => void;
  textareaRef: Ref<HTMLTextAreaElement>;
  labels: SignalLabels & ComponentProps<typeof MessageItem>["labels"] & {
    newTask: string; running: string;
    noMessages: string; finalAnswer: string;
    /** Code blocks in the transcript: copy and fold (CP-F11). */
    code: CodeBlockLabels;
    outcomeDone: string; outcomeChecks: string; outcomeCopyFinal: string; outcomeOpenChanges: string; outcomeOpenInIde: string;
    start: string;
    approvalTitle: string; gateApprove: string; gateApproveContinue: string;
    loadEarlier: string; backToLatest: string; historyWindow: string;
    localRuntime: string; worktreeRuntime: string; runtimeUnknown: string;
    plan: string;
    planRunning: string; planWaiting: string; planSubagents: string; planSubagentsOpen: string; planSubagentUnnamed: string;
    retry: string; retryCurrentSettingsHint?: string; failureTitle: string; childRestartHint: string;
    runningElsewhereNotice: string;
  };
  // The composer's own copy (app copy + the config-dependent picker placeholder).
  composerLabels: ComposerCopy;
  onGoalChange: (value: string) => void;
  onModelChange: (value: string) => void;
  onApproveGate: (gateId: string) => void;
  onLoadOlderMessages: () => void;
  onJumpToLatest: () => void;
  onCancel: () => void;
  onRetry: () => void;
  onSubmit: (event: FormEvent<HTMLFormElement>) => void;
};

export function ThreadWorkspace({
  session,
  runtime,
  messages,
  hasOlderMessages,
  historicalMessages,
  loadingOlderMessages,
  running,
  statusLabel,
  statusDetail,
  runningElsewhere,
  workspaceName,
  workspacePath,
  modelRef,
  models,
  modelPending,
  recentModelRefs,
  onOpenSettings,
  effort,
  effortOptions,
  agent,
  policy,
  onPolicyChange,
  onEffortChange,
  onPickContextFiles,
  onPickContextFolder,
  onRemoveContextPath,
  quotes,
  contextPaths,
  notice,
  resolution,
  tasks,
  delegationControl,
  renderRuntimeRow, onRemember,
  goal,
  busy,
  workflowSummary,
  subagents,
  onOpenSubagent,
  events,
  onOpenChecks,
  onOpenContext,
  onOpenChanges,
  onOpenInIde,
  textareaRef,
  labels,
  composerLabels,
  onGoalChange,
  onModelChange,
  onApproveGate,
  onLoadOlderMessages,
  onJumpToLatest,
  onCancel,
  onRetry,
  onSubmit,
}: Props) {
  const threadViewRef = useRef<HTMLDivElement | null>(null);
  const live = useContext(LiveHarnessContext);
  const answerCommitted = useLiveAnswerCommitted(live?.runId, messages.at(-1));
  const external = isExternal(session);
  const stickToBottom = useRef(true);

  useEffect(() => {
    const element = threadViewRef.current;
    if (!element || historicalMessages || !stickToBottom.current) return;
    const frame = window.requestAnimationFrame(() => {
      element.scrollTop = element.scrollHeight;
    });
    return () => window.cancelAnimationFrame(frame);
  }, [historicalMessages, messages.length, running, live]);

  // Rows the layer presents itself (task_result) are rendered by their own components.
  const overrides = new Map<Message, ReactNode>();
  for (const message of messages) {
    if (renderRuntimeRow) {
      const row = renderRuntimeRow(message);
      if (row) overrides.set(message, row);
    }
  }
  const entries = groupEntries(messages, running, overrides);
  // What this window already showed of the thread is history and stays still (drawn-messages.ts).
  const settledThrough = useSettledThrough(session.id, messages.at(-1)?.seq);
  const signals = useThreadSignals(external ? "" : session.id, running, events);
  const { whisper, openContext } = useContextWhisper(external ? "" : session.id, running, onOpenContext);
  const action = useJumpToAction(); // the attention line points at the approval card or failure block below

  return (
    <CodeBlockLabelsContext.Provider value={labels.code}>
    <div className="thread-view">
      <div
        className="ledger-scroll"
        ref={threadViewRef}
        onScroll={(event) => {
          const element = event.currentTarget;
          stickToBottom.current = element.scrollHeight - element.scrollTop - element.clientHeight < 120;
        }}
      >
        <div className="ledger">
          <ThreadIntro
            session={session}
            runtime={runtime}
            running={running}
            statusLabel={statusLabel}
            statusDetail={statusDetail}
            resolution={resolution}
            signals={external ? <span>{harnessName(session.harness!)}</span> : <SignalChips checks={signals.checks} usage={signals.usage} whisper={whisper} labels={labels} onOpenChecks={onOpenChecks} onOpenContext={openContext} />}
            labels={labels}
          />

          <ThreadAttention session={session} running={running} statusLabel={statusLabel} statusDetail={statusDetail} labels={labels} approvalShown={Boolean(workflowSummary)} onJump={external ? undefined : action.jump} />
          {notice}

          {runningElsewhere && <p className="notice-line tone-info" role="status"><Icon name="local" size={14} />{labels.runningElsewhereNotice}</p>}

          {!external && <ThreadProgress
            running={running}
            status={session.status}
            workflow={workflowSummary}
            subagents={subagents}
            onOpenSubagent={onOpenSubagent}
            now={signals.tool && nowText(signals.tool, labels)}
            labels={{
              plan: labels.plan,
              running: labels.planRunning,
              waiting: labels.planWaiting,
              subagents: labels.planSubagents,
              subagentsOpen: labels.planSubagentsOpen,
              subagentUnnamed: labels.planSubagentUnnamed,
            }}
          />}

          <section className="message-list">
            {(hasOlderMessages || historicalMessages) && (
              <div className="thread-history-controls">
                {historicalMessages && <span>{labels.historyWindow}</span>}
                <div>
                  {hasOlderMessages && (
                    <button type="button" className="btn btn-ghost btn-sm" disabled={loadingOlderMessages} onClick={onLoadOlderMessages}>
                      {labels.loadEarlier}
                    </button>
                  )}
                  {historicalMessages && (
                    <button type="button" className="btn btn-ghost btn-sm" disabled={loadingOlderMessages} onClick={onJumpToLatest}>
                      {labels.backToLatest}
                    </button>
                  )}
                </div>
              </div>
            )}

            {entries.map((entry) =>
              entry.kind === "work" ? (
                <WorkGroup
                  key={`work-${entry.messages[0].seq}`}
                  messages={entry.messages} commands={entry.commands} live={entry.live}
                  settled={entry.messages[0].seq <= settledThrough} labels={labels}
                />
              ) : (
                overrides.get(entry.message) ?? (
                  <MessageItem
                    key={`${entry.message.seq}-${entry.message.role}`}
                    message={entry.message} settled={entry.message.seq <= settledThrough}
                    labels={labels} onRemember={onRemember}
                  />
                )
              ),
            )}

            {external && live && !historicalMessages && !answerCommitted && <HarnessTurn view={live} labels={composerLabels} />}
            {!messages.length && !live && (
              running
                ? <LoadingState compact tone="accent" label={labels.running} />
                : <EmptyState compact title={labels.noMessages} />
            )}
          </section>

          {tasks}

          <div ref={action.ref} className="thread-actions">
          {workflowSummary && session.status === "waiting_gate" && (
            <ApprovalCard
              summary={workflowSummary}
              busy={busy}
              approveLabels={{ approve: labels.gateApprove, continue: labels.gateApproveContinue }}
              titleLabel={labels.approvalTitle}
              onApprove={onApproveGate}
            />
          )}

          <ThreadOutcome
            session={session}
            messages={messages}
            historical={historicalMessages}
            running={running}
            busy={busy}
            settled={resolution?.tone === "done"}
            failureHeadline={statusDetail || statusLabel}
            checks={external ? undefined : signals.checks}
            labels={labels}
            onRetry={onRetry}
            onOpenChecks={onOpenChecks}
            onOpenChanges={onOpenChanges}
            onOpenInIde={onOpenInIde}
          />
          </div>
        </div>
      </div>

      <ThreadComposer
        runtime={runtime}
        copy={composerLabels}
        projectName={workspaceName}
        projectPath={workspacePath}
        modelRef={modelRef}
        models={models}
        modelPending={modelPending}
        recentModelRefs={recentModelRefs}
        onOpenSettings={onOpenSettings}
        effort={effort}
        effortOptions={effortOptions}
        agent={agent}
        policy={policy}
        delegationControl={delegationControl}
        contextPaths={contextPaths}
        goal={goal}
        running={running}
        busy={busy}
        textareaRef={textareaRef}
        onGoalChange={onGoalChange}
        onModelChange={onModelChange}
        onPolicyChange={onPolicyChange}
        onEffortChange={onEffortChange}
        onPickContextFiles={onPickContextFiles}
        onPickContextFolder={onPickContextFolder}
        onRemoveContextPath={onRemoveContextPath}
        quotes={quotes} readOnlyHint={isChildSession(session) ? labels.childRestartHint : undefined}
        onCancel={onCancel} onSubmit={onSubmit}
      />
    </div>
    </CodeBlockLabelsContext.Provider>
  );
}

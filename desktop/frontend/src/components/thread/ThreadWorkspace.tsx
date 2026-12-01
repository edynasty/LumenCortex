import { useEffect, useRef } from "react";
import type { FormEvent, ReactNode, Ref } from "react";
import type { AgentEffort, AgentPolicy, Message, RuntimeEvent, Session, SessionRuntime, WorkflowSummary } from "../../types";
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
import type { RememberLabels, RememberNote } from "./RememberAction";
import { ThreadIntro, type ThreadResolution } from "./ThreadIntro";
import { ThreadOutcome } from "./ThreadOutcome";
import { ThreadProgress } from "./ThreadProgress";
import { nowText, SignalChips, ThreadAttention, useJumpToAction, type SignalLabels } from "./ThreadSignals";
import { useThreadSignals } from "./useThreadSignals";
import { ThreadComposer } from "./ThreadComposer";
import { WorkGroup } from "./WorkGroup";

type Props = {
  session: Session;
  runtime: SessionRuntime;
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
  activeSubagents: number;
  events: RuntimeEvent[]; // the window's events for this thread: its run's live tool and usage
  onOpenChecks?: () => void; // absent where no Inspector shows this thread's checks
  textareaRef: Ref<HTMLTextAreaElement>;
  labels: SignalLabels & {
    newTask: string; running: string;
    noMessages: string; finalAnswer: string;
    start: string;
    roleUser: string; roleAssistant: string;
    roleTool: string; roleSystem: string;
    approvalTitle: string; gateApprove: string; gateApproveContinue: string;
    loadEarlier: string; backToLatest: string; historyWindow: string;
    localRuntime: string; worktreeRuntime: string;
    plan: string;
    planRunning: string; planWaiting: string; planSubagents: string;
    copy: string; copied: string;
    retry: string; failureTitle: string;
    workTitle: string; workCalls: string;
    showOutput: string; hideOutput: string;
    runningElsewhereNotice: string; runtimeNotice: string;
    originToolInterrupted: string; originToolInterruptedBody: string;
    originCompletionBlocked: string; originResume: string; originTurn: string;
    originImported: string; originImportedNotice: string; originImportedMarker: string;
  } & RememberLabels;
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

type Entry = { kind: "message"; message: Message } | { kind: "work"; messages: Message[]; live: boolean };

function messageOrigin(message: Message): string {
  const value = message.json;
  if (value && typeof value === "object" && !Array.isArray(value)) {
    const origin = (value as Record<string, unknown>).origin;
    if (typeof origin === "string") return origin;
  }
  return "";
}

// Consecutive tool calls without an origin fold into one work group. The group that ends the
// transcript while the run is live stays open and carries the running indicator.
function groupEntries(messages: Message[], running: boolean, overrides: Map<Message, ReactNode>): Entry[] {
  const entries: Entry[] = [];
  let work: Message[] = [];
  const flush = (live: boolean) => {
    if (work.length) entries.push({ kind: "work", messages: work, live });
    work = [];
  };
  for (const message of messages) {
    const isWork = message.role === "tool" && !messageOrigin(message) && !overrides.has(message);
    if (isWork) {
      work.push(message);
      continue;
    }
    flush(false);
    entries.push({ kind: "message", message });
  }
  flush(running);
  return entries;
}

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
  activeSubagents,
  events,
  onOpenChecks,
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
  const stickToBottom = useRef(true);

  useEffect(() => {
    const element = threadViewRef.current;
    if (!element || historicalMessages || !stickToBottom.current) return;
    const frame = window.requestAnimationFrame(() => {
      element.scrollTop = element.scrollHeight;
    });
    return () => window.cancelAnimationFrame(frame);
  }, [historicalMessages, messages.length, running]);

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
  const signals = useThreadSignals(session.id, running, events);
  const action = useJumpToAction(); // the attention line points at the approval card or failure block below

  return (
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
            signals={<SignalChips checks={signals.checks} usage={signals.usage} labels={labels} onOpenChecks={onOpenChecks} />}
            labels={labels}
          />

          <ThreadAttention session={session} running={running} statusLabel={statusLabel} statusDetail={statusDetail} labels={labels} approvalShown={Boolean(workflowSummary)} onJump={action.jump} />
          {notice}

          {runningElsewhere && <p className="notice-line tone-info" role="status"><Icon name="local" size={14} />{labels.runningElsewhereNotice}</p>}

          <ThreadProgress
            running={running}
            status={session.status}
            workflow={workflowSummary}
            activeSubagents={activeSubagents}
            now={signals.tool && nowText(signals.tool, labels)}
            labels={{
              plan: labels.plan,
              running: labels.planRunning,
              waiting: labels.planWaiting,
              subagents: labels.planSubagents,
            }}
          />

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
                  messages={entry.messages} live={entry.live}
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

            {!messages.length && (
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
            running={running}
            busy={busy}
            settled={resolution?.tone === "done"}
            failureHeadline={statusDetail || statusLabel}
            labels={labels}
            onRetry={onRetry}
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
        quotes={quotes}
        onCancel={onCancel}
        onSubmit={onSubmit}
      />
    </div>
  );
}

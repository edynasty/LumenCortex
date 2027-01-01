import { useContext, useMemo, useRef, type ComponentProps, type FormEvent, type ReactNode, type Ref } from "react";
import { HarnessContext, harnessName, isExternal, useLiveAnswerCommitted } from "../../app/hooks/useHarness";
import { useAnswerOutline } from "../../app/hooks/useLiveReply";
import type { Place } from "../../lib/projects";
import { sessionPhase } from "../../lib/session-phase";
import { isChildSession } from "../../lib/session-ui";
import type { AgentEffort, AgentPolicy, Message, RuntimeEvent, Session, SessionRuntimeView, SubagentNode, WorkflowSummary } from "../../types";
import type { ComposerAgent, ComposerCopy } from "../composer/Composer";
import type { PickerOption } from "../composer/ComposerPickers";
import type { QuoteChips } from "../composer/SelectionQuotes";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import type { SettingsPane } from "../settings/SettingsView";
import { ApprovalCard } from "./ApprovalCard";
import { CodeBlockLabelsContext, type CodeBlockLabels } from "./CodeBlock";
import { useSettledThrough } from "./drawn-messages";
import { JumpToLatest } from "./JumpToLatest";
import { HarnessTurn, LiveHarnessContext } from "./LiveHarness";
import type { RememberNote } from "./RememberAction";
import { RunLine, type RunLineLabels } from "./RunLine";
import { groupEntries, turnItems } from "./thread-entries";
import { ThreadComposer } from "./ThreadComposer";
import { ThreadIntro, type ThreadResolution } from "./ThreadIntro";
import { ThreadOutcome } from "./ThreadOutcome";
import { UnknownStatus, useContextWhisper, WhisperChip, type SignalLabels } from "./ThreadSignals";
import { Transcript } from "./Transcript";
import { useThreadFollow } from "./useThreadFollow";
import { useThreadSignals } from "./useThreadSignals";
import { changedFiles, type WorkCall } from "./work-log";

type Props = {
  session: Session;
  runtime: SessionRuntimeView;
  messages: Message[];
  /** Core has answered with the thread's rows; until then an empty thread is not said to be empty. */
  loaded: boolean;
  hasOlderMessages: boolean;
  historicalMessages: boolean;
  loadingOlderMessages: boolean;
  running: boolean;
  activeRunId?: string;
  statusLabel: string;
  statusDetail: string;
  runningElsewhere: boolean;
  place: Place;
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
  /** One line above the composer, about what it would send. */
  notice?: ReactNode;
  /** One line at the end of the thread, about its current run. */
  runNotice?: ReactNode;
  resolution?: ThreadResolution;
  reviewLabel?: string;
  // The execution task cards (C3) and the delegation control in the composer.
  tasks?: ReactNode;
  delegationControl?: ReactNode;
  // Renders a runtime row the thread presents itself (task_result); null keeps the default row.
  renderRuntimeRow?: (message: Message) => ReactNode | null;
  onRemember?: RememberNote;
  goal: string;
  busy: boolean;
  workflowSummary?: WorkflowSummary | null;
  /** The thread's active subagents, for the live line's quick jump (INN-05). */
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
  labels: SignalLabels & RunLineLabels & ComponentProps<typeof Transcript>["labels"] & ComponentProps<typeof ThreadOutcome>["labels"] & {
    noMessages: string;
    /** Code blocks in the transcript: copy and fold (CP-F11). */
    code: CodeBlockLabels;
    approvalTitle: string; gateApprove: string; gateApproveContinue: string;
    loadEarlier: string; backToLatest: string; historyWindow: string;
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
  loaded,
  hasOlderMessages,
  historicalMessages,
  loadingOlderMessages,
  running,
  activeRunId,
  statusLabel,
  statusDetail,
  runningElsewhere,
  place,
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
  runNotice,
  resolution,
  reviewLabel,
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
  const scroller = useRef<HTMLDivElement>(null);
  const ledger = useRef<HTMLDivElement>(null);
  const external = isExternal(session);
  const harness = useContext(LiveHarnessContext);
  const controls = useContext(HarnessContext);
  const answerCommitted = useLiveAnswerCommitted(harness?.runId, messages.at(-1));
  const follow = useThreadFollow({ scroller, content: ledger, ready: loaded, firstSeq: messages[0]?.seq, historical: historicalMessages });

  const entries = useMemo(() => groupEntries(messages, running, (message) => Boolean(renderRuntimeRow?.(message))), [messages, running, renderRuntimeRow]);
  const settledThrough = useSettledThrough(session.id, messages.at(-1)?.seq);
  const signals = useThreadSignals(external ? "" : session.id, running, events, activeRunId);
  const { whisper, openContext } = useContextWhisper(external ? "" : session.id, running, onOpenContext);

  // The call the run is in is the live line; the log has it once it is done.
  const log = entries.at(-1);
  const current = running && log?.kind === "work" ? log.items.findLast((item): item is WorkCall => item.kind === "call" && item.state === "running") : undefined;
  const writing = useAnswerOutline(session.id).findLast((answer) => answer.seq === undefined);
  const phase = sessionPhase(session.status, running);
  const files = useMemo(() => changedFiles(turnItems(entries)), [entries]);
  const reviewable = !place.loose || files > 0;
  const humanGate = workflowSummary?.pendingGates?.some((gate) => gate.type === "human");
  const step = workflowSummary && !workflowSummary.terminal ? workflowSummary.currentTitle || workflowSummary.currentAction : undefined;
  const harnessTurn = external && harness && !historicalMessages && !answerCommitted ? harness : undefined;

  return (
    <CodeBlockLabelsContext.Provider value={labels.code}>
    <div className="thread-view">
      <div className="ledger-scroll" ref={scroller}>
        <div className="ledger" ref={ledger}>
          <ThreadIntro session={session} resolution={resolution}>
            {external && <span>{harnessName(session.harness!, controls?.registry)}</span>}
            {whisper && <WhisperChip whisper={whisper} labels={labels} onOpen={openContext} />}
          </ThreadIntro>

          {(hasOlderMessages || historicalMessages) && (
            <div className="thread-history-controls">
              {historicalMessages && <span>{labels.historyWindow}</span>}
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
          )}

          <section className="message-list">
            <Transcript
              sessionId={session.id}
              messages={messages}
              entries={entries}
              current={current}
              settledThrough={settledThrough}
              historical={historicalMessages}
              renderRow={renderRuntimeRow}
              onRemember={onRemember}
              labels={labels}
            />
            {harnessTurn && <HarnessTurn view={harnessTurn} labels={composerLabels} />}
            {running && !historicalMessages && (
              <RunLine
                sessionId={session.id}
                attempt={writing?.attempt}
                call={current ?? (signals.tool && !writing ? { tool: signals.tool.name, target: "", moreTargets: 0 } : undefined)}
                step={step}
                startedAt={signals.times.startedAt}
                usage={signals.usage}
                subagents={subagents}
                onOpenSubagent={onOpenSubagent}
                speaking={Boolean(harnessTurn?.text || harnessTurn?.thought || harnessTurn?.activities?.length)}
                labels={labels}
              />
            )}
            {loaded && !messages.length && !running && <EmptyState compact title={labels.noMessages} />}
          </section>

          {runNotice}
          {runningElsewhere && <p className="notice-line" role="status"><Icon name="local" size={14} />{labels.runningElsewhereNotice}</p>}
          {phase === "unknown" && <UnknownStatus status={session.status} labels={labels} />}
          {tasks}
          {phase === "gate" && (workflowSummary && humanGate ? (
            <ApprovalCard
              summary={workflowSummary}
              busy={busy}
              approveLabels={{ approve: labels.gateApprove, continue: labels.gateApproveContinue }}
              titleLabel={labels.approvalTitle}
              onApprove={onApproveGate}
            />
          ) : <p className="notice-line tone-warn" role="status"><Icon name="gate" size={14} />{labels.signalGate}</p>)}
          <ThreadOutcome
            session={session}
            messages={messages}
            historical={historicalMessages}
            running={running}
            busy={busy}
            settled={resolution?.tone === "done"}
            reviewLabel={reviewable ? reviewLabel : undefined}
            failureHeadline={statusDetail || (phase === "failed" ? statusLabel : "")}
            checks={external ? undefined : signals.checks}
            ms={signals.times.ms}
            usage={signals.usage}
            files={files}
            labels={labels}
            onRetry={onRetry}
            onOpenChecks={onOpenChecks}
            onOpenChanges={reviewable ? onOpenChanges : undefined}
            onOpenInIde={reviewable ? onOpenInIde : undefined}
          />
        </div>
      </div>

      <ThreadComposer
        runtime={runtime}
        copy={composerLabels}
        place={place}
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
        notice={notice}
        overlay={<JumpToLatest open={Boolean(follow.away) || historicalMessages} fresh={follow.away !== false && follow.away.fresh} onJump={historicalMessages ? onJumpToLatest : follow.jump} />}
        readOnlyHint={isChildSession(session) ? labels.childRestartHint : undefined}
        onCancel={onCancel} onSubmit={onSubmit}
      />
    </div>
    </CodeBlockLabelsContext.Provider>
  );
}

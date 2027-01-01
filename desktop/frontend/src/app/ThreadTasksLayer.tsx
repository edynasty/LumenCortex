import { useCallback, useMemo, type ReactNode } from "react";
import { DelegationControl } from "../components/thread/DelegationControl";
import { ExecutionTasks } from "../components/thread/ExecutionTasks";
import { TaskResultNotice } from "../components/thread/TaskResultNotice";
import type { ThreadResolution } from "../components/thread/ThreadIntro";
import type { RememberNote } from "../components/thread/RememberAction";
import { bridge } from "../lib/bridge";
import { presentError } from "../lib/error-presentation";
import { latestTaskResults, stopOutcomeNotice, taskResultOf } from "../lib/execution-tasks";
import type { AppCopy } from "../lib/i18n/app-copy";
import { reviewReady } from "../lib/session-phase";
import { isRunningElsewhere } from "../lib/session-status";
import { sessionUI } from "../lib/session-ui";
import type { Delegation, Message, RuntimeEvent, Session, StopOutcome, SubagentNode } from "../types";
import { useThreadTasks } from "./hooks/useThreadTasks";

export type ThreadTaskExtras = {
  resolution?: ThreadResolution;
  reviewLabel?: string;
  tasks: ReactNode;
  delegationControl: ReactNode;
  renderRuntimeRow: (message: Message) => ReactNode | null;
  // "Remember" on a message: a user note of this thread (ADR-0010).
  onRemember: RememberNote;
};

type Props = {
  session: Session;
  events: RuntimeEvent[];
  subagents: SubagentNode[];
  subagentsIncomplete?: boolean;
  messages: Message[];
  running: boolean;
  busy: boolean;
  labels: AppCopy;
  onRefreshThread: (sessionId: string) => Promise<void>;
  onOpenSession: (sessionId: string) => void;
  onDelegationChange: (sessionId: string, delegation: Delegation) => void;
  // The thread agent's delegation ceiling and the explanation shown when it leaves no choice.
  delegationCeiling: Delegation;
  delegationCappedReason?: string;
  children: (extras: ThreadTaskExtras) => ReactNode;
};

// ThreadTasksLayer gives a thread its C3 surface (ADR-0006 D2/D4): the objective's resolution, the run's
// review hint, the delegation grant, execution task cards and task_result rows. Every value is read from
// Core (Task State, SubagentTree, the transcript); the layer stores none of them.
export function ThreadTasksLayer({
  session,
  events,
  subagents,
  subagentsIncomplete,
  messages,
  running,
  busy,
  labels,
  onRefreshThread,
  onOpenSession,
  onDelegationChange,
  delegationCeiling,
  delegationCappedReason,
  children,
}: Props) {
  const ui = sessionUI(session);
  const present = useCallback((error: string) => presentError(labels, error), [labels]);
  const stopNotice = useCallback((outcome: StopOutcome) => stopOutcomeNotice(labels, outcome), [labels]);
  const thread = useThreadTasks({
    sessionId: session.id,
    events,
    subagents,
    refreshThread: onRefreshThread,
    presentError: present,
    stopNotice,
  });
  const remember = useCallback<RememberNote>(async (text) => {
    try {
      await bridge.editTaskNote(session.id, { text });
      return "";
    } catch (err) {
      return presentError(labels, String(err));
    }
  }, [session.id, labels]);
  // Stable while its words are, so that typing in the composer does not draw the transcript again.
  const renderRuntimeRow = useCallback((message: Message) => {
    const result = taskResultOf(message);
    return result && <TaskResultNotice key={`${message.seq}-task-result`} seq={message.seq} result={result} labels={labels} onOpen={onOpenSession} />;
  }, [labels, onOpenSession]);
  const results = useMemo(() => latestTaskResults(messages), [messages]);

  const info = thread.info;
  let resolution: ThreadTaskExtras["resolution"];
  if (info?.state.resolution) {
    const state = info.state.resolution.state;
    const tone = state === "done" || state === "dropped" ? state : "open";
    const text = tone === "done" ? labels.taskResolutionDone : tone === "dropped" ? labels.taskResolutionDropped : labels.taskResolutionOpen;
    resolution = { tone, label: text, title: `${labels.taskResolution}: ${text}` };
  }

  // Core refuses a proposal's Start under the parent's run lock: while it runs here or elsewhere.
  const parentBusy = running || isRunningElsewhere(session.status, running);

  return (
    <>
      {children({
        resolution,
        reviewLabel: reviewReady(info, session.status, running) ? labels.taskReadyForReview : undefined,
        tasks: (
          <ExecutionTasks
            tasks={thread.tasks}
            nodes={subagents}
            subagentsIncomplete={subagentsIncomplete}
            results={results}
            parentBusy={parentBusy}
            pending={thread.pending}
            notice={thread.notice}
            labels={labels}
            onStart={(taskId) => void thread.start(taskId)}
            onStop={(sessionId) => void thread.stop(sessionId)}
            onOpen={onOpenSession}
          />
        ),
        delegationControl: (
          <DelegationControl
            value={ui.delegation}
            fixed={Boolean(ui.parentSessionId)}
            disabled={busy}
            ceiling={delegationCeiling}
            cappedReason={delegationCappedReason}
            labels={labels}
            onChange={(value) => onDelegationChange(session.id, value)}
          />
        ),
        renderRuntimeRow,
        onRemember: remember,
      })}
    </>
  );
}

import { useRef, type Dispatch, type FormEvent, type SetStateAction } from "react";
import { composeFollowUpInput } from "../agent-config";
import { composeQuotedInput, quotesSendable, type EditorSelectionQuote, type QuoteCopy, type QuoteTarget } from "./useEditorSelectionQuotes";
import { bridge } from "../../lib/bridge";
import { fill } from "../../lib/i18n/fill";
import { continueAgentRun, startAgentRun, withStartedRow } from "../../lib/agent-pause-points";
import { isStartOutcomeUnknown } from "../../lib/start-refusal";
import { stopOutcomeNotice, type StopNoticeCopy } from "../../lib/execution-tasks";
import type { AppNotice } from "../NoticeToast";
import { approveGateAndContinue, GateStartError } from "../../lib/workflow-gate";
import { isChildSession } from "../../lib/session-ui";
import { flushSync } from "react-dom";
import type { AgentConfig, RuntimeKind, Session, WorkflowSummary, WorkspaceState } from "../../types";
import { beginWorkspaceUpdate, readWorkspace } from "./useWorkspaceController";

export type ReviewInstructionOutcome = {
  status: "sent" | "refused" | "not_sent" | "unknown";
  reason?: string;
};

type OwnerSnapshot = {
  workspace: string;
  sessionId: string;
  epoch: number;
  isSameSelection: () => boolean;
  isSameWorkspace: () => boolean;
};

type Options = {
  selectedSessionId: string;
  /** The open thread; undefined for a new conversation, whose submit creates one. */
  currentSession?: Session;
  running: boolean;
  busy: boolean;
  workspace: string;
  workspaceGeneration?: number;
  goal: string;
  contextPaths: string[];
  // i18n header for the context-path block appended to a follow-up turn.
  contextLabel: string;
  /** Editor selection quotes: written into the message text, never into contextPaths (DT-D12). */
  quotes: readonly EditorSelectionQuote[];
  /** Where the quotes go; a quote not confirmed for it, or from another project, stops the send. */
  quoteTarget: QuoteTarget;
  quoteCopy: QuoteCopy & { blocked: string };
  clearQuotes: () => void;
  runtimeKind: RuntimeKind;
  getAgentConfig: () => AgentConfig;
  setWorkspaceState: Dispatch<SetStateAction<WorkspaceState>>;
  /**
   * A new conversation has become this thread: show it where the conversation was (the Agents route,
   * or the IDE's Agent panel). Called after the session list contains it.
   */
  onCreated: (sessionId: string) => void;
  /** Review feedback went to this thread: show its conversation. */
  onReviewSent: (sessionId: string) => void;
  setGoal: Dispatch<SetStateAction<string>>;
  clearContextPaths: () => void;
  setRuntimeKind: Dispatch<SetStateAction<RuntimeKind>>;
  setBusy: Dispatch<SetStateAction<boolean>>;
  setError: Dispatch<SetStateAction<string>>;
  /** Words for Core's answer to the thread's Stop; an unknown or truncated answer is an error, the rest a notice. */
  stopCopy: StopNoticeCopy;
  onNotice: (notice: AppNotice) => void;
  refreshCurrent: (sessionId?: string) => Promise<void>;
  resetSessionRuntime: () => void;
  /** The workflow summary the conversation shows; a gate is approved from it. */
  workflowSummary: WorkflowSummary | null;
  replaceWorkflowSummary: (summary: WorkflowSummary | null) => void;
  /** Message shown when Core persisted the session but worktree attachment failed (SR-06). */
  worktreeProvisionFailed?: string;
  /** Message shown when a direct execution entry is blocked on a child session (SR-09). */
  childRestartHint?: string;
};

export function useAgentActions({
  selectedSessionId,
  currentSession,
  running,
  busy,
  workspace,
  workspaceGeneration = 0,
  goal,
  contextPaths,
  contextLabel,
  quotes,
  quoteTarget,
  quoteCopy,
  clearQuotes,
  runtimeKind,
  getAgentConfig,
  setWorkspaceState,
  onCreated,
  onReviewSent,
  setGoal,
  clearContextPaths,
  setRuntimeKind,
  setBusy,
  setError,
  stopCopy,
  onNotice,
  refreshCurrent,
  resetSessionRuntime,
  workflowSummary,
  replaceWorkflowSummary,
  worktreeProvisionFailed,
  childRestartHint,
}: Options) {
  const activeOwnerRef = useRef({ workspace, workspaceGeneration, sessionId: selectedSessionId, epoch: 0 });
  if (
    activeOwnerRef.current.workspace !== workspace ||
    activeOwnerRef.current.workspaceGeneration !== workspaceGeneration ||
    activeOwnerRef.current.sessionId !== selectedSessionId
  ) {
    activeOwnerRef.current = {
      workspace,
      workspaceGeneration,
      sessionId: selectedSessionId,
      epoch: activeOwnerRef.current.epoch + 1,
    };
  }

  function captureOwner(targetSessionId = selectedSessionId): OwnerSnapshot {
    const { workspace: ws, workspaceGeneration: wsGen, epoch } = activeOwnerRef.current;
    return {
      workspace: ws,
      sessionId: targetSessionId,
      epoch,
      isSameSelection: () =>
        activeOwnerRef.current.workspace === ws &&
        activeOwnerRef.current.workspaceGeneration === wsGen &&
        activeOwnerRef.current.sessionId === targetSessionId &&
        activeOwnerRef.current.epoch === epoch,
      isSameWorkspace: () =>
        activeOwnerRef.current.workspace === ws &&
        activeOwnerRef.current.workspaceGeneration === wsGen,
    };
  }

  const childGuardMessage = childRestartHint
    || "A child runs only with its parent's authority and limits: start it again from the parent session's task.";
  const isBlockedChild = (targetSession?: Session) => Boolean(targetSession && isChildSession(targetSession));

  // R3-D2: Reconcile workspace state and per-thread authoritative state independently so a failure in
  // bridge.state() never prevents refreshCurrent/workflowSummary from running (and vice versa), while
  // guarding writes against workspace switches (R3-D1).
  async function reconcileAuthoritative(sessionId: string, owner: OwnerSnapshot): Promise<unknown> {
    if (!owner.isSameWorkspace()) return undefined;
    const [stateResult, threadResult] = await Promise.allSettled([
      readWorkspace(setWorkspaceState),
      refreshCurrent(sessionId),
    ]);
    if (stateResult.status === "rejected") return stateResult.reason;
    if (threadResult.status === "rejected") return threadResult.reason;
    return undefined;
  }

  // A failed Start is reported. When its effect is unknown (the answer and the receipt were both lost),
  // the run may have started: Core's state is read again rather than the Start sent again.
  async function startFailed(sessionId: string, err: unknown, owner = captureOwner(sessionId)) {
    if (owner.isSameSelection()) setError(String(err));
    if (!isStartOutcomeUnknown(String(err))) return;
    await reconcileAuthoritative(sessionId, owner);
  }

  async function startAgent(sessionId = selectedSessionId) {
    if (!sessionId || busy) return;
    if (currentSession && sessionId === currentSession.id && isBlockedChild(currentSession)) {
      setError(childGuardMessage);
      return;
    }
    const owner = captureOwner(sessionId);
    setBusy(true);
    setError("");
    try {
      const outcome = await startAgentRun(sessionId, getAgentConfig());
      if (owner.isSameWorkspace()) await readWorkspace(setWorkspaceState, (state) => withStartedRow(state, outcome));
    } catch (err) {
      await startFailed(sessionId, err, owner);
    } finally {
      setBusy(false);
    }
  }

  async function submitTask(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const typed = goal.trim();
    if (!typed || !workspace || busy) return;
    // Checked again at send against the target this render shows: a quote never rides to a thread,
    // checkout or project it was not confirmed for, however the state moved in between (CP-F03).
    if (quoteTarget.workspace !== workspace || !quotesSendable(quotes, quoteTarget)) {
      setError(quoteCopy.blocked);
      return;
    }
    const task = composeQuotedInput(typed, quotes, quoteCopy, quoteTarget);

    if (currentSession) {
      if (isBlockedChild(currentSession)) {
        setError(childGuardMessage);
        return;
      }
      if (running) return;
      const targetSession = currentSession.id;
      const owner = captureOwner(targetSession);
      setBusy(true);
      setError("");
      try {
        // Attachments ride in the message text: Core's continue input is plain text, and session
        // context paths exist only at creation. The chips show the user exactly what is appended.
        await continueAgentRun(targetSession, composeFollowUpInput(task, contextPaths, contextLabel), getAgentConfig());
        if (owner.isSameSelection()) {
          setGoal("");
          clearContextPaths();
          clearQuotes();
        }
        const readErr = await reconcileAuthoritative(targetSession, owner);
        if (readErr && owner.isSameSelection()) setError(String(readErr));
      } catch (err) {
        await startFailed(targetSession, err, owner);
      } finally {
        setBusy(false);
      }
      return;
    }

    const owner = captureOwner("");
    const commitCreated = beginWorkspaceUpdate(setWorkspaceState);
    setBusy(true);
    setError("");
    try {
      const created = await bridge.createSessionWithRuntime(task, contextPaths, runtimeKind, "HEAD");
      if (!owner.isSameWorkspace()) return;
      // A new thread is named by its goal; quoted code would become its title, so it keeps what the
      // user typed as its title (the same UI title a rename sets).
      // The thread exists once Core created it: a failed title write keeps it, under Core's title.
      const session = quotes.length
        ? await bridge.updateSessionUI(created.id, { title: typed }).then(
          (result) => result.session ?? created,
          (err: unknown) => {
            console.warn("UpdateSessionUI failed for a new thread", err);
            return created;
          },
        )
        : created;
      if (!owner.isSameWorkspace()) return;
      // The session list commits before the conversation moves to it: a tab for a thread must never
      // render without it.
      flushSync(() => commitCreated((current) => ({
        ...current,
        sessions: [session, ...current.sessions.filter((item) => item.id !== session.id)],
      })));
      onCreated(session.id);
      resetSessionRuntime();
      setGoal("");
      clearContextPaths();
      clearQuotes();
      setRuntimeKind("local");

      // SR-06: Core persisted the session, but worktree provisioning failed. We already navigated to
      // the persisted thread so retrying never creates duplicate sessions; do NOT silently auto-start
      // a local run when the user requested an isolated worktree.
      if (created.worktreeError) {
        const message = worktreeProvisionFailed
          ? fill(worktreeProvisionFailed, { error: created.worktreeError })
          : `Worktree creation failed (session created in local mode, run not started): ${created.worktreeError}`;
        setError(message);
        return;
      }

      try {
        const outcome = await startAgentRun(session.id, getAgentConfig());
        if (owner.isSameWorkspace()) await readWorkspace(setWorkspaceState, (state) => withStartedRow(state, outcome));
      } catch (err) {
        await startFailed(session.id, err, owner);
      }
    } catch (err) {
      if (owner.isSameSelection()) setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  // The thread's Stop is the subtree Stop (ADR-0006 D4): it ends this thread's run and every task and
  // subagent it started that this process runs. Cancelling the run alone would leave its tasks running.
  // Core's answer is a request per run, not a stop: nothing is marked stopped or interrupted here; the
  // state read afterwards shows when runs end. What Core could not ask to stop is said, never dropped.
  async function cancelAgent() {
    if (!selectedSessionId || busy) return;
    const targetSession = selectedSessionId;
    const owner = captureOwner(targetSession);
    setBusy(true);
    setError("");
    try {
      const notice = stopOutcomeNotice(stopCopy, await bridge.cancelSubtree(targetSession));
      if (owner.isSameSelection()) {
        if (notice?.tone === "danger") setError(notice.text);
        else if (notice) onNotice({ text: notice.text });
      }
      const readErr = await reconcileAuthoritative(targetSession, owner);
      if (readErr && owner.isSameSelection()) setError(String(readErr));
    } catch (err) {
      if (owner.isSameSelection()) setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function approveGate(gateId: string) {
    if (!selectedSessionId || busy || !workflowSummary) return;
    const targetSession = selectedSessionId;
    const owner = captureOwner(targetSession);
    setBusy(true);
    setError("");
    try {
      const outcome = await approveGateAndContinue(targetSession, workflowSummary, gateId, getAgentConfig, async (summary) => {
        // R3-D1: Never write thread A's workflow summary onto thread B after a switch (or A->B->A).
        if (owner.isSameSelection()) replaceWorkflowSummary(summary);
        if (owner.isSameWorkspace()) await refreshCurrent(targetSession);
      });
      // Approval committed (and Start succeeded when no human gate remained). Reconcile authoritative
      // workspace and thread state independently so a bridge.state() failure never blocks refreshCurrent
      // and never masks the committed action (SR-05, R3-D2).
      const readErr = await reconcileAuthoritative(targetSession, owner);
      if (owner.isSameSelection()) {
        const errToShow = readErr ?? outcome.refreshError;
        if (errToShow) setError(String(errToShow));
      }
    } catch (err) {
      if (err instanceof GateStartError) {
        // Approval stood on Core; only the follow-up Start failed or its outcome is unknown (HB-D07, SR-05).
        // Guard every thread-scoped state write with owner.isSameSelection() so A never pollutes B (R3-D1).
        if (owner.isSameSelection()) replaceWorkflowSummary(err.summary);
        if (err.unknown) {
          await startFailed(targetSession, err.cause, owner);
          return;
        }
        if (owner.isSameSelection()) setError(String(err.cause));
        await reconcileAuthoritative(targetSession, owner);
        return;
      }
      if (owner.isSameSelection()) setError(String(err));
      // A refused approval may have been made from a summary Core no longer holds: show the current one.
      if (owner.isSameWorkspace()) await refreshCurrent(targetSession).catch(() => undefined);
    } finally {
      setBusy(false);
    }
  }

  async function retryCurrent() {
    if (!currentSession || running || busy) return;
    if (isBlockedChild(currentSession)) {
      setError(childGuardMessage);
      return;
    }
    const targetSession = currentSession.id;
    const owner = captureOwner(targetSession);
    setBusy(true);
    setError("");
    try {
      await continueAgentRun(
        targetSession,
        "Retry the previous incomplete attempt. Re-read the durable thread context, identify why the previous run stopped or failed, continue from the current workspace state, and verify the result.",
        getAgentConfig(),
      );
      const readErr = await reconcileAuthoritative(targetSession, owner);
      if (readErr && owner.isSameSelection()) setError(String(readErr));
    } catch (err) {
      await startFailed(targetSession, err, owner);
    } finally {
      setBusy(false);
    }
  }

  async function sendReviewInstruction(path: string, instruction: string): Promise<ReviewInstructionOutcome> {
    if (!currentSession || running || busy) return { status: "not_sent" };
    if (isBlockedChild(currentSession)) {
      setError(childGuardMessage);
      return { status: "refused", reason: childGuardMessage };
    }
    const targetSession = currentSession.id;
    const owner = captureOwner(targetSession);
    setBusy(true);
    setError("");
    try {
      const prompt = [
        `Review feedback for ${path}:`,
        instruction,
        "",
        "Address this feedback in the current task, inspect the relevant code before editing, and verify the resulting change.",
      ].join("\n");
      await continueAgentRun(targetSession, prompt, getAgentConfig());
      const readErr = await reconcileAuthoritative(targetSession, owner);
      if (owner.isSameSelection()) {
        if (readErr) setError(String(readErr));
        onReviewSent(targetSession);
      }
      return { status: "sent" };
    } catch (err) {
      await startFailed(targetSession, err, owner);
      const reason = String(err);
      return { status: isStartOutcomeUnknown(reason) ? "unknown" : "not_sent", reason };
    } finally {
      setBusy(false);
    }
  }

  return {
    startAgent,
    submitTask,
    cancelAgent,
    approveGate,
    retryCurrent,
    sendReviewInstruction,
  };
}

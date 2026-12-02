import type { Dispatch, FormEvent, SetStateAction } from "react";
import { composeFollowUpInput } from "../agent-config";
import { composeQuotedInput, quotesSendable, type EditorSelectionQuote, type QuoteCopy, type QuoteTarget } from "./useEditorSelectionQuotes";
import { bridge } from "../../lib/bridge";
import { continueAgentRun, startAgentRun, withStartedRow } from "../../lib/agent-pause-points";
import { isStartOutcomeUnknown } from "../../lib/start-refusal";
import { stopOutcomeNotice, type StopNoticeCopy } from "../../lib/execution-tasks";
import type { AppNotice } from "../NoticeToast";
import { approveGateAndContinue, GateStartError } from "../../lib/workflow-gate";
import { isChildSession } from "../../lib/session-ui";
import { flushSync } from "react-dom";
import type { AgentConfig, RuntimeKind, Session, WorkflowSummary, WorkspaceState } from "../../types";

type Options = {
  selectedSessionId: string;
  /** The open thread; undefined for a new conversation, whose submit creates one. */
  currentSession?: Session;
  running: boolean;
  busy: boolean;
  workspace: string;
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
  const childGuardMessage = childRestartHint
    || "A child runs only with its parent's authority and limits: start it again from the parent session's task.";
  const isBlockedChild = (targetSession?: Session) => Boolean(targetSession && isChildSession(targetSession));
  // A failed Start is reported. When its effect is unknown (the answer and the receipt were both lost),
  // the run may have started: Core's state is read again rather than the Start sent again.
  async function startFailed(sessionId: string, err: unknown) {
    setError(String(err));
    if (!isStartOutcomeUnknown(String(err))) return;
    try {
      setWorkspaceState(await bridge.state());
      await refreshCurrent(sessionId);
    } catch {
      // The message already says the state is uncertain; a failed re-read leaves the last one shown.
    }
  }

  async function startAgent(sessionId = selectedSessionId) {
    if (!sessionId || busy) return;
    if (currentSession && sessionId === currentSession.id && isBlockedChild(currentSession)) {
      setError(childGuardMessage);
      return;
    }
    setBusy(true);
    setError("");
    try {
      const outcome = await startAgentRun(sessionId, getAgentConfig());
      setWorkspaceState(withStartedRow(await bridge.state(), outcome));
    } catch (err) {
      await startFailed(sessionId, err);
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
      setBusy(true);
      setError("");
      try {
        // Attachments ride in the message text: Core's continue input is plain text, and session
        // context paths exist only at creation. The chips show the user exactly what is appended.
        await continueAgentRun(currentSession.id, composeFollowUpInput(task, contextPaths, contextLabel), getAgentConfig());
        setGoal("");
        clearContextPaths();
        clearQuotes();
        setWorkspaceState(await bridge.state());
        await refreshCurrent(currentSession.id);
      } catch (err) {
        await startFailed(currentSession.id, err);
      } finally {
        setBusy(false);
      }
      return;
    }

    setBusy(true);
    setError("");
    try {
      const created = await bridge.createSessionWithRuntime(task, contextPaths, runtimeKind, "HEAD");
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
      // The session list commits before the conversation moves to it: a tab for a thread must never
      // render without it.
      flushSync(() => setWorkspaceState((current) => ({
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
          ? worktreeProvisionFailed.replace("{error}", created.worktreeError)
          : `Worktree creation failed (session created in local mode, run not started): ${created.worktreeError}`;
        setError(message);
        return;
      }

      try {
        const outcome = await startAgentRun(session.id, getAgentConfig());
        setWorkspaceState(withStartedRow(await bridge.state(), outcome));
      } catch (err) {
        await startFailed(session.id, err);
      }
    } catch (err) {
      setError(String(err));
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
    setBusy(true);
    setError("");
    try {
      const notice = stopOutcomeNotice(stopCopy, await bridge.cancelSubtree(selectedSessionId));
      if (notice?.tone === "danger") setError(notice.text);
      else if (notice) onNotice({ text: notice.text });
      setWorkspaceState(await bridge.state());
      await refreshCurrent(selectedSessionId);
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function approveGate(gateId: string) {
    if (!selectedSessionId || busy || !workflowSummary) return;
    setBusy(true);
    setError("");
    try {
      const outcome = await approveGateAndContinue(selectedSessionId, workflowSummary, gateId, getAgentConfig, async (summary) => {
        replaceWorkflowSummary(summary);
        await refreshCurrent(selectedSessionId);
      });
      // Approval committed (and Start succeeded when no human gate remained). Reconcile authoritative
      // workspace and thread state independently so a read failure never masks the committed action (SR-05).
      try {
        setWorkspaceState(await bridge.state());
        await refreshCurrent(selectedSessionId);
        if (outcome.refreshError) setError(String(outcome.refreshError));
      } catch (readErr) {
        setError(String(readErr));
      }
    } catch (err) {
      if (err instanceof GateStartError) {
        // Approval stood on Core; only the follow-up Start failed or its outcome is unknown (HB-D07, SR-05).
        replaceWorkflowSummary(err.summary);
        if (err.unknown) {
          await startFailed(selectedSessionId, err.cause);
          return;
        }
        setError(String(err.cause));
        try {
          setWorkspaceState(await bridge.state());
          await refreshCurrent(selectedSessionId);
        } catch {
          // Keep the Start failure visible; never report a committed approval as approval rejected.
        }
        return;
      }
      setError(String(err));
      // A refused approval may have been made from a summary Core no longer holds: show the current one.
      await refreshCurrent(selectedSessionId).catch(() => undefined);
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
    setBusy(true);
    setError("");
    try {
      await continueAgentRun(
        currentSession.id,
        "Retry the previous incomplete attempt. Re-read the durable thread context, identify why the previous run stopped or failed, continue from the current workspace state, and verify the result.",
        getAgentConfig(),
      );
      setWorkspaceState(await bridge.state());
      await refreshCurrent(currentSession.id);
    } catch (err) {
      await startFailed(currentSession.id, err);
    } finally {
      setBusy(false);
    }
  }

  async function sendReviewInstruction(path: string, instruction: string) {
    if (!currentSession || running || busy) return;
    if (isBlockedChild(currentSession)) {
      setError(childGuardMessage);
      return;
    }
    setBusy(true);
    setError("");
    try {
      const prompt = [
        `Review feedback for ${path}:`,
        instruction,
        "",
        "Address this feedback in the current task, inspect the relevant code before editing, and verify the resulting change.",
      ].join("\n");
      await continueAgentRun(currentSession.id, prompt, getAgentConfig());
      setWorkspaceState(await bridge.state());
      onReviewSent(currentSession.id);
      await refreshCurrent(currentSession.id);
    } catch (err) {
      await startFailed(currentSession.id, err);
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

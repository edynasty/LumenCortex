import type { Dispatch, FormEvent, SetStateAction } from "react";
import { composeFollowUpInput } from "../agent-config";
import { bridge } from "../../lib/bridge";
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
  refreshCurrent: (sessionId?: string) => Promise<void>;
  resetSessionRuntime: () => void;
  replaceWorkflowSummary: (summary: WorkflowSummary | null) => void;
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
  refreshCurrent,
  resetSessionRuntime,
  replaceWorkflowSummary,
}: Options) {
  async function startAgent(sessionId = selectedSessionId) {
    if (!sessionId || busy) return;
    setBusy(true);
    setError("");
    try {
      const session = await bridge.startAgent(sessionId, getAgentConfig());
      const nextState = await bridge.state();
      setWorkspaceState({
        ...nextState,
        sessions: nextState.sessions.map((item) => item.id === session.id ? session : item),
      });
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function submitTask(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const task = goal.trim();
    if (!task || !workspace || busy) return;

    if (currentSession) {
      if (running) return;
      setBusy(true);
      setError("");
      try {
        // Attachments ride in the message text: Core's continue input is plain text, and session
        // context paths exist only at creation. The chips show the user exactly what is appended.
        await bridge.continueAgent(currentSession.id, composeFollowUpInput(task, contextPaths, contextLabel), getAgentConfig());
        setGoal("");
        clearContextPaths();
        setWorkspaceState(await bridge.state());
        await refreshCurrent(currentSession.id);
      } catch (err) {
        setError(String(err));
      } finally {
        setBusy(false);
      }
      return;
    }

    setBusy(true);
    setError("");
    try {
      const session = await bridge.createSessionWithRuntime(task, contextPaths, runtimeKind, "HEAD");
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
      setRuntimeKind("local");

      try {
        const started = await bridge.startAgent(session.id, getAgentConfig());
        const nextState = await bridge.state();
        setWorkspaceState({
          ...nextState,
          sessions: nextState.sessions.map((item) => item.id === started.id ? started : item),
        });
      } catch (err) {
        setError(String(err));
      }
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  // The thread's Stop is the subtree Stop (ADR-0006 D4): it ends this thread's run and every task and
  // subagent it started that this process runs. Cancelling the run alone would leave its tasks running.
  async function cancelAgent() {
    if (!selectedSessionId || busy) return;
    setBusy(true);
    setError("");
    try {
      await bridge.cancelSubtree(selectedSessionId);
      setWorkspaceState(await bridge.state());
      await refreshCurrent(selectedSessionId);
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function approveGate(gateId: string) {
    if (!selectedSessionId || busy) return;
    setBusy(true);
    setError("");
    try {
      const summary = await bridge.approveWorkflowGate(selectedSessionId, gateId);
      replaceWorkflowSummary(summary);
      await refreshCurrent(selectedSessionId);

      const stillWaiting = (summary.pendingGates || []).some((gate) => gate.type === "human");
      if (!stillWaiting) {
        await bridge.startAgent(selectedSessionId, getAgentConfig());
      }
      setWorkspaceState(await bridge.state());
      await refreshCurrent(selectedSessionId);
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function retryCurrent() {
    if (!currentSession || running || busy) return;
    setBusy(true);
    setError("");
    try {
      await bridge.continueAgent(
        currentSession.id,
        "Retry the previous incomplete attempt. Re-read the durable thread context, identify why the previous run stopped or failed, continue from the current workspace state, and verify the result.",
        getAgentConfig(),
      );
      setWorkspaceState(await bridge.state());
      await refreshCurrent(currentSession.id);
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function sendReviewInstruction(path: string, instruction: string) {
    if (!currentSession || running || busy) return;
    setBusy(true);
    setError("");
    try {
      const prompt = [
        `Review feedback for ${path}:`,
        instruction,
        "",
        "Address this feedback in the current task, inspect the relevant code before editing, and verify the resulting change.",
      ].join("\n");
      await bridge.continueAgent(currentSession.id, prompt, getAgentConfig());
      setWorkspaceState(await bridge.state());
      onReviewSent(currentSession.id);
      await refreshCurrent(currentSession.id);
    } catch (err) {
      setError(String(err));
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

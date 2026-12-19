import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentActions } from "../app/hooks/useAgentActions";
import { useSessionRuntimeState } from "../app/hooks/useSessionRuntimeState";
import { ReviewWorkspace } from "../components/review/ReviewWorkspace";
import { copy } from "./i18n/app-copy";
import type { Session, WorkflowGateSummary, WorkflowSummary } from "../types";

const mocks = vi.hoisted(() => ({
  approveWorkflowGate: vi.fn(),
  startAgent: vi.fn(),
  continueAgent: vi.fn(),
  cancelSubtree: vi.fn(),
  createSessionWithRuntime: vi.fn(),
  updateSessionUI: vi.fn(),
  state: vi.fn(),
  getSession: vi.fn(),
  messagePage: vi.fn(),
  workflowSummary: vi.fn(),
  subagentTree: vi.fn(),
  sessionCheckpoints: vi.fn(),
  gitStatus: vi.fn(),
  gitDiff: vi.fn(),
  sessionGitStatus: vi.fn(),
  sessionGitDiff: vi.fn(),
  worktreeConflicts: vi.fn(),
  sessionChecks: vi.fn(),
  taskState: vi.fn(),
  inspectSessionWorktree: vi.fn(),
  sessionRuntime: vi.fn(),
  worktreeHandoffStatus: vi.fn(),
}));

vi.mock("./bridge", () => ({
  bridge: mocks,
  onRuntimeEvent: () => () => {},
}));

const gate = (id: string): WorkflowGateSummary => ({
  id,
  type: "human",
  title: id,
  description: "",
});
const summary = (pendingGates: WorkflowGateSummary[], id = "wf"): WorkflowSummary => ({
  id,
  title: id,
  currentAction: "",
  currentTitle: "",
  terminal: false,
  status: pendingGates.length ? "waiting_gate" : "running",
  canFinish: false,
  pendingGates,
  revision: "rev-1",
});

const sessionA: Session = {
  id: "session-A",
  createdAt: "2026-12-03T00:00:00Z",
  updatedAt: "2026-12-03T00:00:00Z",
  status: "waiting_gate",
  goal: "Thread A",
};
const sessionB: Session = {
  id: "session-B",
  createdAt: "2026-12-03T00:00:00Z",
  updatedAt: "2026-12-03T00:00:00Z",
  status: "waiting_gate",
  goal: "Thread B",
};
const childSession: Session = {
  id: "child-1",
  createdAt: "2026-12-03T00:00:00Z",
  updatedAt: "2026-12-03T00:00:00Z",
  status: "failed",
  kind: "child",
  parentSessionId: "session-A",
  goal: "Child worker",
};

describe("R3 Workpack D — Approval Cross-Thread Isolation, Independent Readback, and Child Review Draft", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.state.mockResolvedValue({ workspace: "/repo-a", sessions: [sessionA, sessionB], activeRuns: [] });
    mocks.getSession.mockImplementation(async (id: string) => (id === "session-A" ? sessionA : sessionB));
    mocks.messagePage.mockResolvedValue({ messages: [], hasMore: false });
    mocks.workflowSummary.mockResolvedValue(summary([]));
    mocks.subagentTree.mockResolvedValue({ nodes: [], incomplete: false });
    mocks.sessionCheckpoints.mockResolvedValue([]);
    const gitStatusPayload = {
      branch: "main",
      files: [{ path: "src/app.ts", index: " ", worktree: "M" }],
    };
    const gitDiffPayload = {
      path: "src/app.ts",
      content: "--- a/src/app.ts\n+++ b/src/app.ts\n@@ -1 +1 @@\n-old\n+new\n",
      bytes: 48,
      truncated: false,
    };
    mocks.gitStatus.mockResolvedValue(gitStatusPayload);
    mocks.gitDiff.mockResolvedValue(gitDiffPayload);
    mocks.sessionGitStatus.mockResolvedValue(gitStatusPayload);
    mocks.sessionGitDiff.mockResolvedValue(gitDiffPayload);
    mocks.worktreeConflicts.mockResolvedValue({ conflicts: [], incomplete: false });
    mocks.sessionChecks.mockResolvedValue({ env: { head: "abc123" }, checks: [] });
    mocks.taskState.mockResolvedValue({ state: { tasks: [], resolution: { state: "done" } } });
    mocks.inspectSessionWorktree.mockResolvedValue({ sessionId: "child-1", runtime: { kind: "local" } });
    mocks.sessionRuntime.mockResolvedValue({ kind: "local", path: "/repo-a" });
    mocks.worktreeHandoffStatus.mockResolvedValue({ available: false });
  });

  // D1: Switching from thread A to thread B (or workspace A to B) while A's approval/start is in flight
  // must NEVER write A's workflowSummary or A's error into thread B.
  it("D1: isolates in-flight thread A approval summary and errors from thread B after switch", async () => {
    const startDeferred = Promise.withResolvers<unknown>();
    mocks.approveWorkflowGate.mockResolvedValueOnce(summary([], "wf-A"));
    mocks.startAgent.mockReturnValueOnce(startDeferred.promise);

    const replaceWorkflowSummary = vi.fn();
    const setError = vi.fn();
    const setWorkspaceState = vi.fn();
    const refreshCurrent = vi.fn().mockResolvedValue(undefined);

    const makeProps = (session: Session, ws: string, wf: WorkflowSummary) => ({
      selectedSessionId: session.id,
      currentSession: session,
      running: false,
      busy: false,
      workspace: ws,
      goal: "",
      contextPaths: [],
      contextLabel: "Context",
      quotes: [],
      quoteTarget: { workspace: ws, checkoutKey: "", label: "Project", id: session.id },
      quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" },
      clearQuotes: vi.fn(),
      runtimeKind: "local" as const,
      getAgentConfig: () => ({ policy: "workspace" as const, maxSteps: 8 }),
      setWorkspaceState,
      onCreated: vi.fn(),
      onReviewSent: vi.fn(),
      setGoal: vi.fn(),
      clearContextPaths: vi.fn(),
      setRuntimeKind: vi.fn(),
      setBusy: vi.fn(),
      setError,
      stopCopy: copy.en,
      onNotice: vi.fn(),
      refreshCurrent,
      resetSessionRuntime: vi.fn(),
      workflowSummary: wf,
      replaceWorkflowSummary,
    });

    const { result, rerender } = renderHook(
      ({ session, ws, wf }) => useAgentActions(makeProps(session, ws, wf)),
      { initialProps: { session: sessionA, ws: "/repo-a", wf: summary([gate("gA")], "wf-A") } },
    );

    let pending!: Promise<void>;
    act(() => {
      pending = result.current.approveGate("gA");
    });

    // Wait for approveWorkflowGate to resolve and startAgent to be invoked while on A.
    await waitFor(() => expect(mocks.startAgent).toHaveBeenCalledTimes(1));

    // User switches to thread B in workspace B before A's startAgent settles.
    replaceWorkflowSummary.mockClear();
    setError.mockClear();
    setWorkspaceState.mockClear();
    rerender({ session: sessionB, ws: "/repo-b", wf: summary([gate("gB")], "wf-B") });

    // A's Start fails with StartOutcomeUnknown.
    await act(async () => {
      startDeferred.reject(new Error("start outcome unknown: the run may have started"));
      await pending;
    });

    // B's workflowSummary, error banner, and workspaceState MUST NOT be polluted by A!
    expect(replaceWorkflowSummary).not.toHaveBeenCalled();
    expect(setError).not.toHaveBeenCalled();
    expect(setWorkspaceState).not.toHaveBeenCalled();
  });

  // D2: bridge.state() and refreshCurrent / bridge.workflowSummary() reconcile independently:
  // a failure in bridge.state() must NOT skip refreshCurrent, and a failure in messagePage must NOT
  // drop workflowSummary inside refreshCurrent.
  it("D2: reconciles refreshCurrent even when bridge.state() fails, and preserves workflowSummary when messagePage fails", async () => {
    mocks.approveWorkflowGate.mockResolvedValueOnce(summary([], "wf-A"));
    mocks.startAgent.mockResolvedValueOnce({ sessionId: "session-A", phase: "admitted" });
    mocks.state.mockRejectedValueOnce(new Error("state read timeout"));

    const refreshCurrent = vi.fn().mockResolvedValue(undefined);
    const setError = vi.fn();

    const { result } = renderHook(() =>
      useAgentActions({
        selectedSessionId: sessionA.id,
        currentSession: sessionA,
        running: false,
        busy: false,
        workspace: "/repo-a",
        goal: "",
        contextPaths: [],
        contextLabel: "Context",
        quotes: [],
        quoteTarget: { workspace: "/repo-a", checkoutKey: "", label: "Project", id: sessionA.id },
        quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" },
        clearQuotes: vi.fn(),
        runtimeKind: "local",
        getAgentConfig: () => ({ policy: "workspace", maxSteps: 8 }),
        setWorkspaceState: vi.fn(),
        onCreated: vi.fn(),
        onReviewSent: vi.fn(),
        setGoal: vi.fn(),
        clearContextPaths: vi.fn(),
        setRuntimeKind: vi.fn(),
        setBusy: vi.fn(),
        setError,
        stopCopy: copy.en,
        onNotice: vi.fn(),
        refreshCurrent,
        resetSessionRuntime: vi.fn(),
        workflowSummary: summary([gate("gA")], "wf-A"),
        replaceWorkflowSummary: vi.fn(),
      }),
    );

    await act(async () => {
      await result.current.approveGate("gA");
    });

    // refreshCurrent was called once during onApproved AND MUST be called again after startAgent
    // even though bridge.state() rejected!
    expect(refreshCurrent).toHaveBeenCalledTimes(2);
    expect(setError).toHaveBeenLastCalledWith("Error: state read timeout");

    // Now verify useSessionRuntimeState.refreshCurrent applies workflowSummary even when messagePage fails.
    const freshSummary = summary([gate("g-new")], "wf-fresh");
    mocks.messagePage.mockResolvedValueOnce({ messages: [], hasMore: false }); // initial load
    mocks.workflowSummary.mockResolvedValueOnce(summary([gate("g-old")], "wf-old")); // initial load
    const runtimeHook = renderHook(() =>
      useSessionRuntimeState({
        selectedSessionId: sessionA.id,
        setWorkspaceState: vi.fn(),
        setError: vi.fn(),
      }),
    );
    await waitFor(() => expect(runtimeHook.result.current.workflowSummary?.id).toBe("wf-old"));

    mocks.messagePage.mockRejectedValueOnce(new Error("messages unavailable"));
    mocks.workflowSummary.mockResolvedValueOnce(freshSummary);

    await act(async () => {
      await runtimeHook.result.current.refreshCurrent(sessionA.id).catch(() => undefined);
    });
    expect(runtimeHook.result.current.workflowSummary?.id).toBe("wf-fresh");
  });

  // D3: Child session ReviewWorkspace preserves the user's draft and surfaces the refusal reason
  // when sendReviewInstruction is blocked by the child guard.
  it("D3: preserves review instruction draft and surfaces refusal reason when blocked on a child session", async () => {
    const setError = vi.fn();
    const { result } = renderHook(() =>
      useAgentActions({
        selectedSessionId: childSession.id,
        currentSession: childSession,
        running: false,
        busy: false,
        workspace: "/repo-a",
        goal: "",
        contextPaths: [],
        contextLabel: "Context",
        quotes: [],
        quoteTarget: { workspace: "/repo-a", checkoutKey: "", label: "Project", id: childSession.id },
        quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" },
        clearQuotes: vi.fn(),
        runtimeKind: "local",
        getAgentConfig: () => ({ policy: "workspace", maxSteps: 8 }),
        setWorkspaceState: vi.fn(),
        onCreated: vi.fn(),
        onReviewSent: vi.fn(),
        setGoal: vi.fn(),
        clearContextPaths: vi.fn(),
        setRuntimeKind: vi.fn(),
        setBusy: vi.fn(),
        setError,
        stopCopy: copy.en,
        onNotice: vi.fn(),
        refreshCurrent: vi.fn().mockResolvedValue(undefined),
        resetSessionRuntime: vi.fn(),
        workflowSummary: null,
        replaceWorkflowSummary: vi.fn(),
        childRestartHint: copy.en.childRestartHint,
      }),
    );

    render(
      <ReviewWorkspace
        sessionId={childSession.id}
        sessionStatus={childSession.status}
        runtime={{ kind: "local", path: "/repo-a" }}
        agentBusy={false}
        agentRunning={false}
        onSendInstruction={result.current.sendReviewInstruction}
        labels={copy.en}
      />,
    );

    const textarea = await screen.findByLabelText(copy.en.reviewInstruction);
    fireEvent.change(textarea, { target: { value: "Keep this important child review draft" } });
    const sendBtn = screen.getByRole("button", { name: copy.en.sendToAgent });
    await act(async () => {
      fireEvent.click(sendBtn);
    });

    expect(mocks.continueAgent).not.toHaveBeenCalled();
    expect((textarea as HTMLTextAreaElement).value).toBe("Keep this important child review draft");
    expect(screen.getByRole("alert")).toHaveTextContent(copy.en.childRestartHint);
  });

  // D1b: A -> B -> A epoch isolation: old in-flight approval on A (epoch 1) returning after
  // switching A -> B -> A (epoch 3) must NOT overwrite fresh A's workflowSummary or error.
  it("D1b: ignores stale A approval settlement after A -> B -> A selection cycle", async () => {
    const startDeferred = Promise.withResolvers<unknown>();
    mocks.approveWorkflowGate.mockResolvedValueOnce(summary([], "wf-A-old"));
    mocks.startAgent.mockReturnValueOnce(startDeferred.promise);

    const replaceWorkflowSummary = vi.fn();
    const setError = vi.fn();
    const makeProps = (session: Session, wf: WorkflowSummary) => ({
      selectedSessionId: session.id,
      currentSession: session,
      running: false,
      busy: false,
      workspace: "/repo-a",
      goal: "",
      contextPaths: [],
      contextLabel: "Context",
      quotes: [],
      quoteTarget: { workspace: "/repo-a", checkoutKey: "", label: "Project", id: session.id },
      quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" },
      clearQuotes: vi.fn(),
      runtimeKind: "local" as const,
      getAgentConfig: () => ({ policy: "workspace" as const, maxSteps: 8 }),
      setWorkspaceState: vi.fn(),
      onCreated: vi.fn(),
      onReviewSent: vi.fn(),
      setGoal: vi.fn(),
      clearContextPaths: vi.fn(),
      setRuntimeKind: vi.fn(),
      setBusy: vi.fn(),
      setError,
      stopCopy: copy.en,
      onNotice: vi.fn(),
      refreshCurrent: vi.fn().mockResolvedValue(undefined),
      resetSessionRuntime: vi.fn(),
      workflowSummary: wf,
      replaceWorkflowSummary,
    });

    const { result, rerender } = renderHook(
      ({ session, wf }) => useAgentActions(makeProps(session, wf)),
      { initialProps: { session: sessionA, wf: summary([gate("gA")], "wf-A-old") } },
    );

    let pending!: Promise<void>;
    act(() => { pending = result.current.approveGate("gA"); });
    await waitFor(() => expect(mocks.startAgent).toHaveBeenCalledTimes(1));

    // Switch A -> B -> A before old A's Start settles.
    rerender({ session: sessionB, wf: summary([gate("gB")], "wf-B") });
    rerender({ session: sessionA, wf: summary([gate("gA-fresh")], "wf-A-fresh") });
    replaceWorkflowSummary.mockClear();
    setError.mockClear();

    await act(async () => {
      startDeferred.reject(new Error("old start failed"));
      await pending;
    });

    expect(replaceWorkflowSummary).not.toHaveBeenCalled();
    expect(setError).not.toHaveBeenCalled();
  });

  // D3b: Root session review instruction preserves draft on continueAgent failure and clears ONLY on sent.
  it("D3b: preserves review draft on send failure and clears draft only when Core accepts", async () => {
    const onReviewSent = vi.fn();
    const { result } = renderHook(() =>
      useAgentActions({
        selectedSessionId: sessionA.id,
        currentSession: sessionA,
        running: false,
        busy: false,
        workspace: "/repo-a",
        goal: "",
        contextPaths: [],
        contextLabel: "Context",
        quotes: [],
        quoteTarget: { workspace: "/repo-a", checkoutKey: "", label: "Project", id: sessionA.id },
        quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" },
        clearQuotes: vi.fn(),
        runtimeKind: "local",
        getAgentConfig: () => ({ policy: "workspace", maxSteps: 8 }),
        setWorkspaceState: vi.fn(),
        onCreated: vi.fn(),
        onReviewSent,
        setGoal: vi.fn(),
        clearContextPaths: vi.fn(),
        setRuntimeKind: vi.fn(),
        setBusy: vi.fn(),
        setError: vi.fn(),
        stopCopy: copy.en,
        onNotice: vi.fn(),
        refreshCurrent: vi.fn().mockResolvedValue(undefined),
        resetSessionRuntime: vi.fn(),
        workflowSummary: null,
        replaceWorkflowSummary: vi.fn(),
      }),
    );

    render(
      <ReviewWorkspace
        sessionId={sessionA.id}
        sessionStatus={sessionA.status}
        runtime={{ kind: "local", path: "/repo-a" }}
        agentBusy={false}
        agentRunning={false}
        onSendInstruction={result.current.sendReviewInstruction}
        labels={copy.en}
      />,
    );

    const textarea = await screen.findByLabelText(copy.en.reviewInstruction);
    fireEvent.change(textarea, { target: { value: "Refactor error branch" } });
    const sendBtn = screen.getByRole("button", { name: copy.en.sendToAgent });

    // Failure keeps draft intact and shows error alert.
    mocks.continueAgent.mockRejectedValueOnce(new Error("run lock held"));
    await act(async () => { fireEvent.click(sendBtn); });
    expect((textarea as HTMLTextAreaElement).value).toBe("Refactor error branch");
    expect(screen.getByRole("alert")).toHaveTextContent("run lock held");
    expect(onReviewSent).not.toHaveBeenCalled();

    // Success clears draft and triggers onReviewSent.
    mocks.continueAgent.mockResolvedValueOnce(sessionA);
    await act(async () => { fireEvent.click(sendBtn); });
    expect((textarea as HTMLTextAreaElement).value).toBe("");
    expect(onReviewSent).toHaveBeenCalledWith(sessionA.id);
  });
});

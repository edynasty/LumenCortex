import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentActions } from "./useAgentActions";
import type { WorkflowSummary } from "../../types";

const mocks = vi.hoisted(() => ({
  startAgent: vi.fn(),
  state: vi.fn(),
  continueAgent: vi.fn(),
  createSessionWithRuntime: vi.fn(),
  createHarnessSession: vi.fn(),
  cancelSubtree: vi.fn(),
  approveWorkflowGate: vi.fn(),
  updateSessionUI: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
}));

const baseSession = {
  id: "session-1",
  createdAt: "2026-09-22T03:00:00Z",
  updatedAt: "2026-09-22T03:00:00Z",
  status: "created",
  goal: "task",
};

const shownSummary: WorkflowSummary = {
  id: "wf", title: "wf", currentAction: "apply", currentTitle: "Apply", terminal: false, status: "waiting_gate", canFinish: false,
  pendingGates: [{ id: "gate-1", type: "human", title: "Gate", description: "" }], revision: "tv3", runId: "run-1", runEpoch: "2",
};

function renderActions(overrides: Partial<Parameters<typeof useAgentActions>[0]> = {}) {
  const setWorkspaceState = vi.fn();
  const onCreated = vi.fn();
  const onReviewSent = vi.fn();
  const setGoal = vi.fn();
  const clearContextPaths = vi.fn();
  const clearQuotes = vi.fn();
  const setRuntimeKind = vi.fn();
  const setBusy = vi.fn();
  const setError = vi.fn();
  const onNotice = vi.fn();
  const refreshCurrent = vi.fn().mockResolvedValue(undefined);
  const resetSessionRuntime = vi.fn();
  const replaceWorkflowSummary = vi.fn();

  const options: Parameters<typeof useAgentActions>[0] = {
    selectedSessionId: "session-1",
    currentSession: baseSession,
    running: false,
    busy: false,
    workspace: "/repo",
    goal: "continue task",
    contextPaths: ["src"],
    contextLabel: "Reference paths",
    quotes: [],
    quoteTarget: { workspace: "/repo", checkoutKey: "", label: "Project checkout", id: "/repo\n" },
    quoteCopy: { header: "Quoted from my editor:", source: "{checkout} @ {revision}", sourceDiff: "{checkout} diff", truncated: "cut", otherCheckout: "other checkout, confirmed", blocked: "confirm or remove" },
    clearQuotes,
    runtimeKind: "local",
    getAgentConfig: () => ({
      modelRef: "demo/model",
      policy: "workspace",
      maxSteps: 24,
    }),
    setWorkspaceState,
    onCreated,
    onReviewSent,
    setGoal,
    clearContextPaths,
    setRuntimeKind,
    setBusy,
    setError,
    stopCopy: {
      taskStopElsewhere: "{count} elsewhere", taskStopNone: "none", taskStopTruncated: "truncated",
      taskStopChanged: "{count} changed", taskStopUnknown: "{count} unknown",
    },
    onNotice,
    refreshCurrent,
    resetSessionRuntime,
    workflowSummary: shownSummary,
    replaceWorkflowSummary,
    ...overrides,
  };

  const hook = renderHook((changes: Partial<typeof options>) => useAgentActions({ ...options, ...changes }), { initialProps: {} });
  return {
    ...hook,
    spies: {
      setWorkspaceState,
      onCreated,
      onReviewSent,
      setGoal,
      clearContextPaths,
      clearQuotes,
      setRuntimeKind,
      setBusy,
      setError,
      onNotice,
      refreshCurrent,
      resetSessionRuntime,
      replaceWorkflowSummary,
    },
  };
}

describe("useAgentActions", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
    mocks.state.mockResolvedValue({
      workspace: "/repo",
      sessions: [baseSession],
      activeRuns: [],
    });
  });

  it("creates an external worktree with its first attachments, then starts that same pinned executor", async () => {
    const created = { ...baseSession, harness: "agy" };
    const config = { harness: "agy", harnessSettings: [{ id: "model", value: "opaque:1" }] };
    mocks.createHarnessSession.mockResolvedValue(created);
    mocks.startAgent.mockResolvedValue({ session: created });
    const { result } = renderActions({ selectedSessionId: "", currentSession: undefined, workspaceGeneration: 7, runtimeKind: "worktree", getAgentConfig: () => config });
    await act(async () => result.current.submitTask({ preventDefault: vi.fn() }));
    expect(mocks.createSessionWithRuntime).not.toHaveBeenCalled();
    expect(mocks.createHarnessSession).toHaveBeenCalledExactlyOnceWith("continue task", ["src"], "worktree", "HEAD", "agy", 7);
    expect(mocks.startAgent).toHaveBeenCalledExactlyOnceWith(created.id, config);
  });

  it("sends external follow-up paths with the visible prompt and refuses every execution entry while not ready", async () => {
    const config = { harness: "omp", harnessSettings: [{ id: "mode", value: "review" }] };
    const options = { currentSession: { ...baseSession, harness: "omp", status: "completed" }, getAgentConfig: () => config };
    const blocked = renderActions({ ...options, harnessBlocked: "Sign in first" });
    await act(async () => {
      await blocked.result.current.submitTask({ preventDefault: vi.fn() });
      await blocked.result.current.startAgent();
      await blocked.result.current.retryCurrent();
      await blocked.result.current.sendReviewInstruction("x", "check");
    });
    expect(mocks.startAgent).not.toHaveBeenCalled();
    expect(mocks.continueAgent).not.toHaveBeenCalled();
    expect(blocked.spies.setGoal).not.toHaveBeenCalled();
    const { result } = renderActions(options);
    await act(async () => result.current.submitTask({ preventDefault: vi.fn() }));
    expect(mocks.continueAgent).toHaveBeenCalledExactlyOnceWith("session-1", "continue task\n\nReference paths:\n- src", { ...config, harnessPaths: ["src"] });
  });

  it("never skips an external thread's initial prompt via follow-up, retry or review", async () => {
    const config = { harness: "omp" };
    const created = { ...baseSession, harness: "omp" };
    mocks.startAgent.mockResolvedValue({ session: { ...created, status: "running" } });
    const { result, spies } = renderActions({ currentSession: created, getAgentConfig: () => config, harnessStartHint: "Start first" });
    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
      await result.current.retryCurrent();
      expect(await result.current.sendReviewInstruction("x", "review")).toEqual({ status: "not_sent", reason: "Start first" });
    });
    expect(mocks.continueAgent).not.toHaveBeenCalled();
    expect(spies.setGoal).not.toHaveBeenCalled();
    expect(spies.setError).toHaveBeenCalledWith("Start first");
    await act(async () => result.current.startAgent());
    expect(mocks.startAgent).toHaveBeenCalledExactlyOnceWith(created.id, config);
  });

  it.each(["", "provisioning failed"])("settles a submitted native worktree across a thread switch (error: %s)", async (worktreeError) => {
    const creation = Promise.withResolvers<typeof baseSession & { worktreeError: string }>();
    mocks.createSessionWithRuntime.mockReturnValue(creation.promise);
    mocks.startAgent.mockResolvedValue({ session: { ...baseSession, status: "running" } });
    const { result, rerender, spies } = renderActions({
      selectedSessionId: "", currentSession: undefined, runtimeKind: "worktree", goal: "submitted", workspaceGeneration: 4,
    });
    const otherGoal = vi.fn();
    const otherQuotes = vi.fn();
    let pending!: Promise<void>;
    act(() => { pending = result.current.submitTask({ preventDefault: vi.fn() }); });
    rerender({ selectedSessionId: "other", currentSession: { ...baseSession, id: "other" }, goal: "new draft", setGoal: otherGoal, clearQuotes: otherQuotes });
    await act(async () => { creation.resolve({ ...baseSession, worktreeError }); await pending; });
    expect(mocks.createSessionWithRuntime).toHaveBeenCalledTimes(1);
    if (worktreeError) {
      expect(mocks.startAgent).not.toHaveBeenCalled();
      expect(spies.onNotice).toHaveBeenCalledWith({ text: expect.stringContaining(worktreeError) });
    } else {
      expect(mocks.startAgent).toHaveBeenCalledExactlyOnceWith(baseSession.id, expect.objectContaining({ modelRef: "demo/model" }));
    }
    expect(spies.onCreated).not.toHaveBeenCalled();
    const consume = spies.setGoal.mock.calls[0][0];
    expect(consume("submitted")).toBe("");
    expect(consume("new draft")).toBe("new draft");
    expect(spies.clearContextPaths).not.toHaveBeenCalled();
    expect(spies.clearQuotes).toHaveBeenCalledTimes(1);
    expect(otherGoal).not.toHaveBeenCalled();
    expect(otherQuotes).not.toHaveBeenCalled();
    expect(spies.setBusy).toHaveBeenLastCalledWith(false);
  });

  it("does not launch a created session or reuse a stale send callback after workspace replacement", async () => {
    const creation = Promise.withResolvers<typeof baseSession & { harness: string }>();
    mocks.createHarnessSession.mockReturnValue(creation.promise);
    const { result, rerender, spies } = renderActions({
      selectedSessionId: "", currentSession: undefined, workspaceGeneration: 4, getAgentConfig: () => ({ harness: "omp" }),
    });
    const submit = result.current.submitTask;
    let pending!: Promise<void>;
    act(() => { pending = submit({ preventDefault: vi.fn() }); });
    rerender({ workspaceGeneration: 5 });
    await act(async () => {
      creation.resolve({ ...baseSession, harness: "omp" });
      await pending;
      await submit({ preventDefault: vi.fn() });
    });
    expect(mocks.createHarnessSession).toHaveBeenCalledTimes(1);
    expect(mocks.startAgent).not.toHaveBeenCalled();
    expect(spies.onCreated).not.toHaveBeenCalled();
    expect(spies.setGoal).not.toHaveBeenCalled();
  });

  it("keeps a fast external turn's terminal row and fetches its transcript without an active run", async () => {
    const created = { ...baseSession, harness: "omp" };
    const completed = { ...created, status: "completed", final: "done" };
    mocks.createHarnessSession.mockResolvedValue(created);
    mocks.startAgent.mockResolvedValue({ session: { ...created, status: "running" } });
    mocks.state.mockResolvedValue({ workspace: "/repo", sessions: [completed], activeRuns: [] });
    const { result, spies } = renderActions({ selectedSessionId: "", currentSession: undefined, getAgentConfig: () => ({ harness: "omp" }) });
    await act(async () => result.current.submitTask({ preventDefault: vi.fn() }));
    expect(spies.setWorkspaceState).toHaveBeenLastCalledWith({ workspace: "/repo", sessions: [completed], activeRuns: [] });
    expect(spies.refreshCurrent).toHaveBeenCalledExactlyOnceWith(created.id);
  });

  it("blocks external prompts and creation while opening a workspace", async () => {
    const getAgentConfig = () => ({ harness: "agy" });
    const draft = renderActions({ selectedSessionId: "", currentSession: undefined, workspaceOpening: true, getAgentConfig });
    const thread = renderActions({ currentSession: { ...baseSession, status: "completed", harness: "agy" }, workspaceOpening: true, getAgentConfig });
    await act(async () => {
      await draft.result.current.submitTask({ preventDefault: vi.fn() });
      await thread.result.current.submitTask({ preventDefault: vi.fn() });
      await thread.result.current.startAgent();
      await thread.result.current.retryCurrent();
      await thread.result.current.sendReviewInstruction("x", "review");
    });
    expect(mocks.createHarnessSession).not.toHaveBeenCalled();
    expect(mocks.startAgent).not.toHaveBeenCalled();
    expect(mocks.continueAgent).not.toHaveBeenCalled();
  });

  it("never starts the wrong executor if creation returns an unpinned row", async () => {
    const creation = Promise.withResolvers<typeof baseSession>();
    mocks.createHarnessSession.mockReturnValue(creation.promise);
    const { result, spies } = renderActions({ selectedSessionId: "", currentSession: undefined, getAgentConfig: () => ({ harness: "agy" }), harnessMismatch: "Wrong executor" });
    const submit = () => result.current.submitTask({ preventDefault: vi.fn() });
    await act(async () => {
      const pending = submit();
      await submit();
      creation.resolve(baseSession);
      await pending;
    });
    expect(mocks.createHarnessSession).toHaveBeenCalledTimes(1);
    expect(mocks.startAgent).not.toHaveBeenCalled();
    expect(spies.setError).toHaveBeenCalledWith("Wrong executor");
    expect(spies.setGoal).not.toHaveBeenCalled();
  });

  it("continues the current thread with the composed agent config", async () => {
    mocks.continueAgent.mockResolvedValue(undefined);
    const { result, spies } = renderActions();

    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
    });

    expect(mocks.continueAgent).toHaveBeenCalledWith(
      "session-1",
      "continue task\n\nReference paths:\n- src",
      expect.objectContaining({
        modelRef: "demo/model",
        policy: "workspace",
      }),
    );
    expect(spies.setGoal.mock.calls[0][0]("continue task")).toBe("");
    expect(spies.refreshCurrent).toHaveBeenCalledWith("session-1");
    expect(spies.setBusy).toHaveBeenNthCalledWith(1, true);
    expect(spies.setBusy).toHaveBeenLastCalledWith(false);
  });

  it("after a Start whose effect is unknown reads Core's state again and never sends the Start again", async () => {
    mocks.continueAgent.mockRejectedValue(new Error("start outcome unknown: the run may have started; Core's state is read again"));
    const { result, spies } = renderActions();

    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
    });

    expect(mocks.continueAgent).toHaveBeenCalledTimes(1);
    expect(spies.setError).toHaveBeenLastCalledWith(expect.stringContaining("start outcome unknown"));
    expect(mocks.state).toHaveBeenCalledTimes(1);
    expect(spies.refreshCurrent).toHaveBeenCalledWith("session-1");
  });

  it("after a refused Start reports Core's reason and reads nothing again", async () => {
    mocks.continueAgent.mockRejectedValue(new Error("start refused: unknown_model"));
    const { result, spies } = renderActions();

    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
    });

    expect(mocks.continueAgent).toHaveBeenCalledTimes(1);
    expect(spies.setError).toHaveBeenLastCalledWith("Error: start refused: unknown_model");
    expect(mocks.state).not.toHaveBeenCalled();
    expect(spies.refreshCurrent).not.toHaveBeenCalled();
  });

  it("creates a new runtime session, resets composer state, then starts the agent", async () => {
    const created = { ...baseSession, id: "session-new", goal: "new task" };
    const started = { ...created, status: "running" };
    mocks.createSessionWithRuntime.mockResolvedValue(created);
    mocks.startAgent.mockResolvedValue(started);
    mocks.state.mockResolvedValue({
      workspace: "/repo",
      sessions: [started],
      activeRuns: [{ sessionId: started.id }],
    });

    const { result, spies } = renderActions({
      selectedSessionId: "",
      currentSession: undefined,
      goal: "new task",
      runtimeKind: "worktree",
    });

    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
    });

    expect(mocks.createSessionWithRuntime).toHaveBeenCalledWith(
      "new task",
      ["src"],
      "worktree",
      "HEAD",
    );
    expect(spies.onCreated).toHaveBeenCalledWith("session-new");
    // The thread is in the session list before the conversation moves to it.
    expect(spies.setWorkspaceState.mock.invocationCallOrder[0]).toBeLessThan(spies.onCreated.mock.invocationCallOrder[0]);
    expect(spies.resetSessionRuntime).toHaveBeenCalled();
    expect(spies.clearContextPaths).toHaveBeenCalled();
    expect(spies.setRuntimeKind).toHaveBeenCalledWith("local");
    expect(mocks.startAgent).toHaveBeenCalledWith("session-new", expect.any(Object));
  });

  it("writes editor selection quotes into the message text, never into the context paths", async () => {
    const created = { ...baseSession, id: "session-new" };
    mocks.createSessionWithRuntime.mockResolvedValue(created);
    mocks.startAgent.mockResolvedValue(created);
    mocks.updateSessionUI.mockResolvedValue({ sessionId: created.id, written: true, session: { ...created, title: "explain" } });
    const quote = {
      id: "q", workspace: "/repo", checkoutKey: "", path: "src/a.ts", startLine: 3, endLine: 4, revision: "abc", checkoutLabel: "Project checkout", snippet: "a\nb", truncated: false,
    };
    const { result, spies } = renderActions({ selectedSessionId: "", currentSession: undefined, goal: "explain", quotes: [quote] });

    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
    });

    expect(mocks.createSessionWithRuntime).toHaveBeenCalledWith(
      "explain\n\nQuoted from my editor:\n\nsrc/a.ts:3-4 (Project checkout @ abc)\n```typescript\na\nb\n```",
      ["src"],
      "local",
      "HEAD",
    );
    // Titled by what was typed, not by the quoted code its goal carries.
    expect(mocks.updateSessionUI).toHaveBeenCalledWith("session-new", { title: "explain" });
    expect(spies.clearQuotes).toHaveBeenCalled();
  });

  // DTI-R-03: the thread exists once created; a failed title write must not strand it or let a
  // second send create another.
  it("keeps and starts a new quoted thread when its title cannot be written", async () => {
    const created = { ...baseSession, id: "session-new" };
    mocks.createSessionWithRuntime.mockResolvedValue(created);
    mocks.startAgent.mockResolvedValue(created);
    mocks.updateSessionUI.mockRejectedValue(new Error("database is locked"));
    const quote = {
      id: "q", workspace: "/repo", checkoutKey: "", path: "src/a.ts", startLine: 3, endLine: 4, revision: "abc", checkoutLabel: "Project checkout", snippet: "a\nb", truncated: false,
    };
    const { result, spies } = renderActions({ selectedSessionId: "", currentSession: undefined, goal: "explain", quotes: [quote] });

    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
    });

    expect(mocks.createSessionWithRuntime).toHaveBeenCalledTimes(1);
    expect(spies.onCreated).toHaveBeenCalledWith("session-new");
    expect(mocks.startAgent).toHaveBeenCalledTimes(1);
    expect(spies.clearQuotes).toHaveBeenCalled();
    expect(spies.setError).not.toHaveBeenCalledWith(expect.stringContaining("database is locked"));
  });

  // CP-F03: the send itself re-checks every quote against the target it goes to.
  it("sends nothing while a quote from another checkout waits for its confirmation, or comes from another project", async () => {
    const base = {
      id: "q", workspace: "/repo", checkoutKey: "", path: "src/a.ts", startLine: 3, endLine: 3, revision: "abc", checkoutLabel: "Project checkout", snippet: "a", truncated: false,
    };
    const worktree = { workspace: "/repo", checkoutKey: "/repo/.wt/x", label: "feat/x", id: "/repo\n/repo/.wt/x" };
    for (const [quote, quoteTarget] of [
      [base, worktree],
      [{ ...base, confirmedFor: "/repo\n/repo/.wt/other" }, worktree],
      [{ ...base, workspace: "/other" }, { workspace: "/repo", checkoutKey: "", label: "Project checkout", id: "/repo\n" }],
    ] as const) {
      mocks.continueAgent.mockReset();
      const { result, spies } = renderActions({ goal: "explain", quotes: [quote], quoteTarget });
      await act(async () => {
        await result.current.submitTask({ preventDefault: vi.fn() });
      });
      expect(mocks.continueAgent).not.toHaveBeenCalled();
      expect(mocks.startAgent).not.toHaveBeenCalled();
      expect(spies.setError).toHaveBeenCalledWith("confirm or remove");
      expect(spies.clearQuotes).not.toHaveBeenCalled();
    }
  });

  it("sends a quote confirmed for this target, saying it came from another checkout", async () => {
    mocks.continueAgent.mockResolvedValue(baseSession);
    const worktree = { workspace: "/repo", checkoutKey: "/repo/.wt/x", label: "feat/x", id: "/repo\n/repo/.wt/x" };
    const quote = {
      id: "q", workspace: "/repo", checkoutKey: "", path: "src/a.ts", startLine: 3, endLine: 3, revision: "abc", checkoutLabel: "Project checkout", snippet: "a", truncated: false, confirmedFor: worktree.id,
    };
    const { result, spies } = renderActions({ goal: "explain", quotes: [quote], quoteTarget: worktree });
    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() });
    });
    expect(mocks.continueAgent.mock.calls[0][1]).toContain("src/a.ts:3 (Project checkout @ abc; other checkout, confirmed)");
    expect(spies.clearQuotes).toHaveBeenCalled();
  });

  it("approves a gate and resumes only when no human gate remains", async () => {
    mocks.approveWorkflowGate.mockResolvedValue({
      pendingGates: [],
    });
    mocks.startAgent.mockResolvedValue({ ...baseSession, status: "running" });
    const { result, spies } = renderActions();

    await act(async () => {
      await result.current.approveGate("gate-1");
    });

    expect(mocks.approveWorkflowGate).toHaveBeenCalledWith("session-1", "gate-1", shownSummary);
    expect(spies.replaceWorkflowSummary).toHaveBeenCalledWith({ pendingGates: [] });
    expect(mocks.startAgent).toHaveBeenCalledWith("session-1", expect.any(Object));
    expect(spies.refreshCurrent).toHaveBeenCalledWith("session-1");
  });

  it("after a refused approval shows why, starts nothing and reads the thread again", async () => {
    mocks.approveWorkflowGate.mockRejectedValue("PRECONDITION_FAILED: ");
    const { result, spies } = renderActions();

    await act(async () => {
      await result.current.approveGate("gate-1");
    });

    expect(spies.setError).toHaveBeenLastCalledWith("PRECONDITION_FAILED: ");
    expect(mocks.startAgent).not.toHaveBeenCalled();
    expect(spies.refreshCurrent).toHaveBeenCalledWith("session-1");
  });

  // HB-D07: after the approval stood, the Start's outcome is unknown; the conversation reconciles with
  // Core's state like any Start and sends neither again.
  it("after an approved gate whose Start outcome is unknown, reads the state again and sends nothing again", async () => {
    mocks.approveWorkflowGate.mockResolvedValue({ pendingGates: [] });
    mocks.startAgent.mockRejectedValue("Error: start outcome unknown: the run may have started; Core's state is read again");
    const { result, spies } = renderActions();

    await act(async () => {
      await result.current.approveGate("gate-1");
    });

    expect(spies.setError).toHaveBeenLastCalledWith(expect.stringContaining("start outcome unknown"));
    expect(mocks.state).toHaveBeenCalled();
    expect(spies.setWorkspaceState).toHaveBeenCalled();
    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(1);
    expect(mocks.startAgent).toHaveBeenCalledTimes(1);
  });

  it("sends review feedback to the thread and shows its conversation", async () => {
    mocks.continueAgent.mockResolvedValue(undefined);
    const { result, spies } = renderActions();

    await act(async () => {
      await result.current.sendReviewInstruction("src/a.ts", "Rename the helper.");
    });

    expect(mocks.continueAgent).toHaveBeenCalledWith("session-1", expect.stringContaining("Review feedback for src/a.ts:"), expect.any(Object));
    expect(spies.onReviewSent).toHaveBeenCalledWith("session-1");
  });

  // The thread's Stop (DT04 StopOutcome): Core's answer is a request, never a stop. Nothing is marked
  // locally; the state read afterwards is the record, and what Core could not ask to stop is said.
  it.each([
    ["every run asked to stop", { requested: ["r1"], elsewhere: [], changed: [], unknown: [], truncated: false }, null, null],
    ["a run held by another process", { requested: [], elsewhere: ["r1"], changed: [], unknown: [], truncated: false }, "1 elsewhere", null],
    ["an unknown state", { requested: ["r1"], elsewhere: [], changed: [], unknown: ["r2"], truncated: false }, null, "1 unknown"],
    ["a truncated list", { requested: ["r1"], elsewhere: [], changed: [], unknown: [], truncated: true }, null, "truncated"],
  ])("Stop with %s says what Core answered and reads the state", async (_name, outcome, notice, error) => {
    mocks.cancelSubtree.mockResolvedValue(outcome);
    const read = { ...baseSession, status: "running" };
    mocks.state.mockResolvedValue({ workspace: "/repo", sessions: [read] });
    const { result, spies } = renderActions({ running: true });
    await act(async () => { await result.current.cancelAgent(); });
    expect(mocks.cancelSubtree).toHaveBeenCalledWith("session-1");
    if (notice) expect(spies.onNotice).toHaveBeenCalledWith({ text: notice });
    else expect(spies.onNotice).not.toHaveBeenCalled();
    if (error) expect(spies.setError).toHaveBeenCalledWith(error);
    else expect(spies.setError).not.toHaveBeenCalledWith(expect.stringMatching(/./));
    // The page takes Core's state as read: the session still says running, not stopped or interrupted.
    expect(spies.setWorkspaceState).toHaveBeenCalledWith({ workspace: "/repo", sessions: [read] });
    expect(spies.refreshCurrent).toHaveBeenCalledWith("session-1");
  });
});

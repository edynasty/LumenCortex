import { act, renderHook, waitFor } from "@testing-library/react";
import { useState, type FormEvent } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { RuntimeEvent, Session, WorkflowSummary, WorkspaceState } from "../../types";
import { useAgentActions } from "./useAgentActions";
import { useRuntimeEvents } from "./useRuntimeEvents";
import { useSessionMaintenanceActions } from "./useSessionMaintenanceActions";
import { useSessionRuntimeState } from "./useSessionRuntimeState";
import { useWorkspaceController } from "./useWorkspaceController";

// OPUS-R5-A01 regression matrix over the production composition: the window controller, the thread
// reads, the runtime notices, the agent actions and the session maintenance actions, wired as App and
// useConversation wire them, with real busy and error state. Only the Wails bridge is a fixture.
//
// useSessionMaintenanceActions.ts:83 (the deletion prune) is the one functional setWorkspaceState call
// in production. It reaches the controller's setState, which captures a fresh sequence and the current
// owner for it: it is a local patch inside the commit boundary, kept and applied again on top of any
// snapshot read issued before it. The "confirmed deletion" cases below are its evidence.

const m = vi.hoisted(() => ({
  state: vi.fn(), openWorkspace: vi.fn(), configState: vi.fn(), missingDirectories: vi.fn(),
  getSession: vi.fn(), messagePage: vi.fn(), workflowSummary: vi.fn(), subagentTree: vi.fn(), sessionCheckpoints: vi.fn(),
  cancelSubtree: vi.fn(), startAgent: vi.fn(), continueAgent: vi.fn(), approveWorkflowGate: vi.fn(),
  watchSessionEvents: vi.fn(async () => undefined),
}));
let emit: (event: RuntimeEvent) => void = () => {};
vi.mock("../../lib/bridge", () => ({ bridge: m, onRuntimeEvent: (fn: typeof emit) => { emit = fn; return () => {}; } }));

const at = (second: number) => `2026-12-03T00:00:${String(second).padStart(2, "0")}Z`;
const row = (status: string, second: number, extra: Partial<Session> = {}): Session =>
  ({ id: "s1", goal: "g", status, createdAt: at(0), updatedAt: at(second), ...extra });
const ws = (workspace: string, generation: number, sessions: Session[], runs: string[] = []): WorkspaceState =>
  ({ workspace, workspaceGeneration: generation, sessions, activeRuns: runs.map((runId) => ({ sessionId: "s1", runId, sessionEpoch: "1" })) });
const running = ws("/a", 1, [row("running", 1)], ["r1"]);
const stopped = ws("/a", 1, [row("interrupted", 9)]);
const notice = (type: string, workspaceGeneration = 1) => ({ type, sessionId: "s1", workspaceGeneration }) as RuntimeEvent;
const ids = (state: WorkspaceState) => state.sessions.map((session) => session.id);
const gate: WorkflowSummary = {
  id: "w1", title: "Task", currentAction: "", currentTitle: "", terminal: false, status: "waiting", canFinish: false,
  pendingGates: [{ id: "g1", type: "human", title: "Approve the plan", description: "" }], revision: "rev-1",
};
const noop = () => {};

function tick(): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  setTimeout(resolve, 0);
  return promise;
}

async function settle() {
  for (let n = 0; n < 6; n++) await tick();
}

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  m.configState.mockResolvedValue({});
  m.missingDirectories.mockResolvedValue([]);
  m.messagePage.mockResolvedValue({ messages: [] });
  m.workflowSummary.mockResolvedValue(null);
  m.subagentTree.mockResolvedValue({ nodes: [], incomplete: false });
  m.sessionCheckpoints.mockResolvedValue([]);
  m.cancelSubtree.mockResolvedValue({ requested: ["r1"], elsewhere: [], changed: [], unknown: [], truncated: false });
  m.continueAgent.mockResolvedValue({ sessionId: "s1", phase: "started" });
});

function mount() {
  return renderHook(() => {
    const [error, setError] = useState("");
    const [busy, setBusy] = useState(false);
    const ctrl = useWorkspaceController({ setError });
    const selected = "s1";
    const currentSession = ctrl.state.sessions.find((session) => session.id === selected);
    const running = ctrl.state.activeRuns.some((run) => run.sessionId === selected);
    const data = useSessionRuntimeState({
      selectedSessionId: selected, workspace: ctrl.state.workspace, workspaceGeneration: ctrl.state.workspaceGeneration,
      setWorkspaceState: ctrl.setState, setError,
    });
    useRuntimeEvents({
      selectedSessionId: selected, workspaceGeneration: ctrl.state.workspaceGeneration ?? 0, setWorkspaceState: ctrl.setState,
      refreshLSPStatus: async () => {}, handleSessionRuntimeEvent: data.handleRuntimeEvent,
    });
    const actions = useAgentActions({
      selectedSessionId: selected, currentSession, running, busy,
      workspace: ctrl.state.workspace, workspaceGeneration: ctrl.state.workspaceGeneration,
      goal: "next turn", contextPaths: [], contextLabel: "", quotes: [],
      quoteTarget: { workspace: ctrl.state.workspace, checkoutKey: "", label: "", id: `${ctrl.state.workspace}\n` },
      quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" }, clearQuotes: noop,
      runtimeKind: "local", getAgentConfig: () => ({ modelRef: "m", policy: "workspace", maxSteps: 1 }), setWorkspaceState: ctrl.setState,
      onCreated: noop, onReviewSent: noop, setGoal: noop, clearContextPaths: noop, setRuntimeKind: noop, setBusy, setError,
      stopCopy: { taskStopElsewhere: "", taskStopNone: "", taskStopTruncated: "", taskStopChanged: "", taskStopUnknown: "" }, onNotice: noop,
      refreshCurrent: data.refreshCurrent, resetSessionRuntime: noop, workflowSummary: gate, replaceWorkflowSummary: noop,
    });
    const maintenance = useSessionMaintenanceActions({
      workspace: ctrl.state.workspace, workspaceGeneration: ctrl.state.workspaceGeneration, selectedSessionId: selected, busy,
      command: "", setWorkspaceState: ctrl.setState, closeSessionTabs: noop, setBusy, setError, setWorktreeCleanupTarget: noop,
      refreshCurrent: data.refreshCurrent, resetSessionRuntime: noop,
    });
    return { ctrl, data, actions, maintenance, error, busy, running };
  });
}

async function mountWith(initial: WorkspaceState) {
  m.state.mockResolvedValueOnce(initial);
  m.getSession.mockResolvedValue(initial.sessions[0]);
  const hook = mount();
  await waitFor(() => expect(hook.result.current.ctrl.state.workspace).toBe(initial.workspace));
  await act(settle);
  expect(hook.result.current.ctrl.state).toEqual(initial);
  return hook;
}

describe("OPUS-R5-A01: one ordering rule for every WorkspaceState writer", () => {
  it.each(["thread read", "State read"])(
    "Stop shows Core's post-stop state when the %s completes first, and Continue, Retry and Review are allowed again",
    async (first) => {
      const { result } = await mountWith(running);
      const state = Promise.withResolvers<WorkspaceState>();
      const thread = Promise.withResolvers<Session>();
      m.state.mockReturnValueOnce(state.promise);
      m.getSession.mockReturnValueOnce(thread.promise);
      await act(async () => {
        const stop = result.current.actions.cancelAgent();
        await settle();
        if (first === "thread read") {
          thread.resolve(stopped.sessions[0]);
          await settle();
          state.resolve(stopped);
        } else {
          state.resolve(stopped);
          await settle();
          thread.resolve(stopped.sessions[0]);
        }
        await stop;
      });
      expect(result.current.ctrl.state.activeRuns).toEqual([]);
      expect(result.current.ctrl.state.sessions[0]?.status).toBe("interrupted");
      expect(result.current.running).toBe(false);

      m.state.mockResolvedValue(stopped);
      m.getSession.mockResolvedValue(stopped.sessions[0]);
      await act(async () => { await result.current.actions.retryCurrent(); });
      await act(async () => { await result.current.actions.submitTask({ preventDefault: noop } as unknown as FormEvent<HTMLFormElement>); });
      let review: unknown;
      await act(async () => { review = await result.current.actions.sendReviewInstruction("a.ts", "rename it"); });
      expect(review).toEqual({ status: "sent" });
      expect(m.continueAgent).toHaveBeenCalledTimes(3);
      expect(result.current.error).toBe("");
    },
  );

  it("Stop racing the lifecycle notices: every post-stop State read counts though the thread patch finished first", async () => {
    const { result } = await mountWith(running);
    const reads = [Promise.withResolvers<WorkspaceState>(), Promise.withResolvers<WorkspaceState>(), Promise.withResolvers<WorkspaceState>()];
    for (const read of reads) m.state.mockReturnValueOnce(read.promise);
    m.getSession.mockResolvedValue(stopped.sessions[0]);
    act(() => {
      emit(notice("run.stopped"));
      emit(notice("session.interrupted"));
    });
    await act(async () => {
      const stop = result.current.actions.cancelAgent();
      await settle();
      for (const read of reads) read.resolve(stopped);
      await stop;
    });
    expect(m.state).toHaveBeenCalledTimes(4);
    expect(result.current.ctrl.state.activeRuns).toEqual([]);
    expect(result.current.ctrl.state.sessions[0]?.status).toBe("interrupted");
  });

  it("two reads of the open thread completing in reverse order never replace Core's newer row with the older one", async () => {
    const { result } = await mountWith(running);
    const first = Promise.withResolvers<Session>();
    const second = Promise.withResolvers<Session>();
    m.getSession.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    await act(async () => {
      const a = result.current.data.refreshCurrent("s1");
      const b = result.current.data.refreshCurrent("s1");
      await settle();
      second.resolve(row("completed", 12));
      await settle();
      first.resolve(row("running", 5));
      await Promise.all([a, b]);
    });
    expect(result.current.ctrl.state.sessions[0]).toEqual(row("completed", 12));
  });

  it("an older State read completing after a newer one never brings back the run the newer one ended", async () => {
    const { result } = await mountWith(running);
    const older = Promise.withResolvers<WorkspaceState>();
    const newer = Promise.withResolvers<WorkspaceState>();
    m.state.mockReturnValueOnce(older.promise).mockReturnValueOnce(newer.promise);
    act(() => {
      emit(notice("session.interrupted"));
      emit(notice("run.stopped"));
    });
    await act(async () => {
      newer.resolve(stopped);
      await settle();
      older.resolve(ws("/a", 1, [row("running", 8)], ["r1"]));
      await settle();
    });
    expect(result.current.ctrl.state.activeRuns).toEqual([]);
    expect(result.current.ctrl.state.sessions[0]?.status).toBe("interrupted");
  });

  it("State read succeeds and the thread read fails: the snapshot stands and the failure is shown", async () => {
    const { result } = await mountWith(running);
    m.state.mockResolvedValueOnce(stopped);
    m.getSession.mockRejectedValueOnce(new Error("thread read failed"));
    await act(async () => { await result.current.actions.cancelAgent(); });
    expect(result.current.ctrl.state.activeRuns).toEqual([]);
    expect(result.current.ctrl.state.sessions[0]?.status).toBe("interrupted");
    expect(result.current.error).toContain("thread read failed");
  });

  it("State read fails and the thread read succeeds: the row is patched, no run state is made up, and the next State read settles it", async () => {
    const { result } = await mountWith(running);
    m.state.mockRejectedValueOnce(new Error("state read failed"));
    m.getSession.mockResolvedValue(stopped.sessions[0]);
    await act(async () => { await result.current.actions.cancelAgent(); });
    expect(result.current.ctrl.state.sessions[0]?.status).toBe("interrupted");
    expect(result.current.ctrl.state.activeRuns).toEqual(running.activeRuns);
    expect(result.current.error).toContain("state read failed");

    m.state.mockResolvedValueOnce(stopped);
    await act(async () => {
      emit(notice("run.stopped"));
      await settle();
    });
    expect(result.current.ctrl.state.activeRuns).toEqual([]);
  });

  it.each(["before", "after"])(
    "a confirmed deletion stays applied when a State read issued before it completes %s the deletion's own read",
    async (when) => {
      const withChild = ws("/a", 1, [row("running", 1), row("completed", 3, { id: "s2" })], ["r1"]);
      const { result } = await mountWith(withChild);
      const early = Promise.withResolvers<WorkspaceState>();
      const own = Promise.withResolvers<WorkspaceState>();
      m.state.mockReturnValueOnce(early.promise).mockReturnValueOnce(own.promise);
      act(() => emit(notice("run.stopped")));
      let done!: Promise<void>;
      act(() => { done = result.current.maintenance.completeWorktreeCleanup(["s2"], "/a"); });
      expect(ids(result.current.ctrl.state)).toEqual(["s1"]);

      const after = ws("/a", 1, [row("interrupted", 9)]);
      if (when === "before") {
        await act(async () => { early.resolve(withChild); await settle(); });
        expect(ids(result.current.ctrl.state)).toEqual(["s1"]);
        await act(async () => { own.resolve(after); await done; });
      } else {
        await act(async () => { own.resolve(after); await done; });
        await act(async () => { early.resolve(withChild); await settle(); });
      }
      expect(result.current.ctrl.state).toEqual(after);
    },
  );

  it("A -> B with the same session id: A's late State failure, thread patch and queued notice never touch B", async () => {
    const { result } = await mountWith(running);
    const aState = Promise.withResolvers<WorkspaceState>();
    const aThread = Promise.withResolvers<Session>();
    m.state.mockReturnValueOnce(aState.promise);
    m.getSession.mockReturnValueOnce(aThread.promise);
    let stop!: Promise<void>;
    await act(async () => {
      stop = result.current.actions.cancelAgent();
      await settle();
    });

    const b = ws("/b", 2, [row("running", 4, { goal: "B's own thread" })], ["rb"]);
    m.openWorkspace.mockResolvedValueOnce(b);
    m.getSession.mockResolvedValue(b.sessions[0]);
    await act(async () => {
      await result.current.ctrl.openWorkspace("/b");
      await settle();
    });
    expect(result.current.ctrl.state).toEqual(b);

    const reads = m.state.mock.calls.length;
    act(() => emit(notice("run.stopped", 1)));
    expect(m.state).toHaveBeenCalledTimes(reads);

    await act(async () => {
      aThread.resolve(row("interrupted", 30, { goal: "A's thread" }));
      aState.reject(new Error("A's state read failed"));
      await stop;
      await settle();
    });
    expect(result.current.ctrl.state).toEqual(b);
    expect(result.current.error).toBe("");
  });

  it("an ordinary State read answered by another workspace never moves the window's owner; Open does", async () => {
    const { result } = await mountWith(running);
    const b = ws("/b", 2, [row("running", 4, { goal: "B's own thread" })], ["rb"]);
    m.state.mockResolvedValueOnce(b);
    await act(async () => {
      emit(notice("run.stopped"));
      await settle();
    });
    expect(result.current.ctrl.state).toEqual(running);

    m.openWorkspace.mockResolvedValueOnce(b);
    m.getSession.mockResolvedValue(b.sessions[0]);
    await act(async () => {
      await result.current.ctrl.openWorkspace("/b");
      await settle();
    });
    expect(result.current.ctrl.state).toEqual(b);
  });

  it("A -> B -> A: reads issued under A's first generation never write A's third", async () => {
    const { result } = await mountWith(running);
    const oldState = Promise.withResolvers<WorkspaceState>();
    const oldThread = Promise.withResolvers<Session>();
    m.state.mockReturnValueOnce(oldState.promise);
    m.getSession.mockReturnValueOnce(oldThread.promise);
    let stop!: Promise<void>;
    await act(async () => {
      stop = result.current.actions.cancelAgent();
      await settle();
    });

    const b = ws("/b", 2, [row("running", 4, { goal: "B's own thread" })], ["rb"]);
    const again = ws("/a", 3, [row("completed", 20)]);
    m.openWorkspace.mockResolvedValueOnce(b).mockResolvedValueOnce(again);
    m.getSession.mockResolvedValue(again.sessions[0]);
    await act(async () => {
      await result.current.ctrl.openWorkspace("/b");
      await result.current.ctrl.openWorkspace("/a");
      await settle();
    });
    expect(result.current.ctrl.state).toEqual(again);

    await act(async () => {
      oldThread.resolve(row("interrupted", 30));
      oldState.resolve(running);
      await stop;
      await settle();
    });
    expect(result.current.ctrl.state).toEqual(again);
  });

  it("approval: the State read after approve-and-start shows the new run though the thread reads finished first", async () => {
    const waiting = ws("/a", 1, [row("waiting", 5)]);
    const { result } = await mountWith(waiting);
    const after = ws("/a", 1, [row("running", 20)], ["r2"]);
    m.approveWorkflowGate.mockResolvedValueOnce({ ...gate, pendingGates: [], revision: "rev-2" });
    m.startAgent.mockResolvedValueOnce({ sessionId: "s1", runId: "r2", phase: "started" });
    m.getSession.mockResolvedValue(after.sessions[0]);
    const state = Promise.withResolvers<WorkspaceState>();
    m.state.mockReturnValueOnce(state.promise);
    await act(async () => {
      const approve = result.current.actions.approveGate("g1");
      await settle();
      expect(m.startAgent).toHaveBeenCalledTimes(1);
      state.resolve(after);
      await approve;
    });
    expect(result.current.ctrl.state).toEqual(after);
    expect(result.current.running).toBe(true);
    expect(result.current.error).toBe("");
  });
});

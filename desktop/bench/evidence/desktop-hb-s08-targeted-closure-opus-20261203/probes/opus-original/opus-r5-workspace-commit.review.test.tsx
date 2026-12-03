// Opus Round 5 independent probe (Invariant A/B: one ordering rule for every WorkspaceState writer).
// Production composition: useWorkspaceController + useRuntimeEvents + useSessionRuntimeState + useAgentActions
// (the thread Stop -> reconcileAuthoritative). Only the Wails bridge is a fixture; every hook, sequence
// and commit rule is the candidate's own. Copy to frontend/test-results and run with vitest.
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { useWorkspaceController } from "../src/app/hooks/useWorkspaceController";
import { useRuntimeEvents } from "../src/app/hooks/useRuntimeEvents";
import { useSessionRuntimeState } from "../src/app/hooks/useSessionRuntimeState";
import { useAgentActions } from "../src/app/hooks/useAgentActions";
import type { RuntimeEvent, Session, WorkspaceState } from "../src/types";

const m = vi.hoisted(() => ({
  state: vi.fn(), openWorkspace: vi.fn(), configState: vi.fn(), missingDirectories: vi.fn(),
  getSession: vi.fn(), messagePage: vi.fn(), workflowSummary: vi.fn(), subagentTree: vi.fn(), sessionCheckpoints: vi.fn(),
  cancelSubtree: vi.fn(),
}));
let emit: (event: RuntimeEvent) => void = () => {};
vi.mock("../src/lib/bridge", () => ({ bridge: m, onRuntimeEvent: (fn: typeof emit) => { emit = fn; return () => {}; } }));

const session = (status: string, at: string): Session => ({ id: "s1", goal: "g", status, createdAt: "2026-12-03T00:00:00Z", updatedAt: at });
const running: WorkspaceState = { workspace: "/a", workspaceGeneration: 1, sessions: [session("running", "2026-12-03T00:00:01Z")], activeRuns: [{ sessionId: "s1", runId: "r1", sessionEpoch: "1" }] };
const stopped: WorkspaceState = { workspace: "/a", workspaceGeneration: 1, sessions: [session("interrupted", "2026-12-03T00:00:09Z")], activeRuns: [] };
const noop = () => {};

function tick(): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  setTimeout(resolve, 0);
  return promise;
}

beforeEach(() => {
  vi.resetAllMocks();
  localStorage.clear();
  m.configState.mockResolvedValue({});
  m.missingDirectories.mockResolvedValue([]);
  m.messagePage.mockResolvedValue({ messages: [] });
  m.workflowSummary.mockResolvedValue(null);
  m.subagentTree.mockResolvedValue([]);
  m.sessionCheckpoints.mockResolvedValue([]);
  m.getSession.mockResolvedValue(running.sessions[0]);
  m.cancelSubtree.mockResolvedValue({ requested: ["r1"], elsewhere: [], changed: [], unknown: [], truncated: false });
});

function mount() {
  return renderHook(() => {
    const ctrl = useWorkspaceController({ setError: noop });
    const data = useSessionRuntimeState({ selectedSessionId: "s1", workspace: ctrl.state.workspace, workspaceGeneration: ctrl.state.workspaceGeneration, setWorkspaceState: ctrl.setState, setError: noop });
    useRuntimeEvents({ selectedSessionId: "s1", workspaceGeneration: ctrl.state.workspaceGeneration ?? 0, setWorkspaceState: ctrl.setState, refreshLSPStatus: async () => {}, handleSessionRuntimeEvent: data.handleRuntimeEvent });
    const actions = useAgentActions({
      selectedSessionId: "s1", currentSession: ctrl.state.sessions[0], running: ctrl.state.activeRuns.some((run) => run.sessionId === "s1"),
      busy: false, workspace: ctrl.state.workspace, workspaceGeneration: ctrl.state.workspaceGeneration, goal: "", contextPaths: [], contextLabel: "",
      quotes: [], quoteTarget: { workspace: "/a", checkoutKey: "", label: "", id: "/a\n" },
      quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" }, clearQuotes: noop,
      runtimeKind: "local", getAgentConfig: () => ({ modelRef: "m", policy: "workspace", maxSteps: 1 }), setWorkspaceState: ctrl.setState,
      onCreated: noop, onReviewSent: noop, setGoal: noop, clearContextPaths: noop, setRuntimeKind: noop, setBusy: noop, setError: noop,
      stopCopy: { taskStopElsewhere: "", taskStopNone: "", taskStopTruncated: "", taskStopChanged: "", taskStopUnknown: "" }, onNotice: noop,
      refreshCurrent: data.refreshCurrent, resetSessionRuntime: noop, workflowSummary: null, replaceWorkflowSummary: noop,
    });
    return { ctrl, actions };
  });
}

async function mountRunning() {
  m.state.mockResolvedValueOnce(running);
  const hook = mount();
  await waitFor(() => expect(hook.result.current.ctrl.state.activeRuns).toHaveLength(1));
  return hook;
}

// Core ended the run while the Stop was in flight: the lifecycle notices are already queued and each
// started a State read; the Stop's own reconcile reads State and the thread in parallel. Every State
// read answers Core's authoritative post-stop snapshot; the thread reads answer first.
it("Stop: post-stop State reads are not discarded because the thread's one-row patch finished first", async () => {
  const { result } = await mountRunning();
  const reads = [Promise.withResolvers<WorkspaceState>(), Promise.withResolvers<WorkspaceState>(), Promise.withResolvers<WorkspaceState>()];
  for (const read of reads) m.state.mockReturnValueOnce(read.promise);
  m.getSession.mockResolvedValue(stopped.sessions[0]);
  act(() => {
    emit({ type: "run.stopped", sessionId: "s1", workspaceGeneration: 1 } as RuntimeEvent);
    emit({ type: "session.interrupted", sessionId: "s1", workspaceGeneration: 1 } as RuntimeEvent);
  });
  await act(async () => {
    const stop = result.current.actions.cancelAgent();
    await tick(); // the thread reads (getSession etc.) settle
    for (const read of reads) read.resolve(stopped);
    await stop;
  });
  const shown = result.current.ctrl.state;
  console.log(`state calls=${m.state.mock.calls.length}; shown status=${shown.sessions[0]?.status} activeRuns=${JSON.stringify(shown.activeRuns)} liveRevision=${result.current.ctrl.liveRevision}`);
  expect(shown.activeRuns).toEqual([]);
});

// Minimal form: only the Stop's own reconcile. Its State read was issued first, its thread read second.
it("Stop: reconcileAuthoritative's own State read survives its sibling refreshCurrent finishing first", async () => {
  const { result } = await mountRunning();
  const read = Promise.withResolvers<WorkspaceState>();
  m.state.mockReturnValueOnce(read.promise);
  m.getSession.mockResolvedValue(stopped.sessions[0]);
  await act(async () => {
    const stop = result.current.actions.cancelAgent();
    await tick();
    read.resolve(stopped);
    await stop;
  });
  const shown = result.current.ctrl.state;
  console.log(`minimal: shown status=${shown.sessions[0]?.status} activeRuns=${JSON.stringify(shown.activeRuns)}`);
  expect(shown.activeRuns).toEqual([]);
});

// Control: the same reads, State answering before the thread read, commit as expected.
it("control: State answering before the thread patch is committed", async () => {
  const { result } = await mountRunning();
  m.state.mockResolvedValueOnce(stopped);
  const session = Promise.withResolvers<Session>();
  m.getSession.mockReturnValueOnce(session.promise);
  await act(async () => {
    const stop = result.current.actions.cancelAgent();
    await tick();
    session.resolve(stopped.sessions[0]);
    await stop;
  });
  expect(result.current.ctrl.state.activeRuns).toEqual([]);
});

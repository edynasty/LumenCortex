import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { approveGateAndContinue } from "./workflow-gate";
import { useAgentActions } from "../app/hooks/useAgentActions";
import { useGateApprovals } from "../components/sessions/useGateApprovals";
import { needsYouEntries, sessionEntries } from "../components/sessions/sessions-model";
import { copy } from "./i18n/app-copy";
import type { Session, WorkflowGateSummary, WorkflowSummary } from "../types";

const mocks = vi.hoisted(() => ({
  approveWorkflowGate: vi.fn(),
  startAgent: vi.fn(),
  state: vi.fn(),
  workflowSummary: vi.fn(),
  getSession: vi.fn(),
  continueAgent: vi.fn(),
  cancelSubtree: vi.fn(),
  createSessionWithRuntime: vi.fn(),
  updateSessionUI: vi.fn(),
}));
vi.mock("./bridge", () => ({ bridge: mocks }));

const gate = (id: string, type = "human"): WorkflowGateSummary => ({
  id, type, title: id, description: "",
});
const summary = (pendingGates: WorkflowGateSummary[]): WorkflowSummary => ({
  id: "wf", title: "wf", currentAction: "", currentTitle: "", terminal: false,
  status: "waiting_gate", canFinish: false, pendingGates, revision: "tv1",
});
const baseSession: Session = {
  id: "session-1",
  createdAt: "2026-12-02T00:00:00Z",
  updatedAt: "2026-12-02T00:00:00Z",
  status: "waiting_gate",
  goal: "Review plan",
};

describe("SR-05: workflow gate approval, start, and authoritative read state separation", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.state.mockResolvedValue({ workspace: "/repo", sessions: [baseSession], activeRuns: [] });
  });

  // Sol SR-05 counterexample #1 (unit level): onApproved UI refresh throwing after approveWorkflowGate
  // commits must NOT prevent startAgentRun from running or report approval_rejected.
  it("approveGateAndContinue still runs startAgent when onApproved throws after approval commits", async () => {
    mocks.approveWorkflowGate.mockResolvedValue(summary([]));
    mocks.startAgent.mockResolvedValue({ sessionId: "session-1", phase: "admitted" });

    const result = await approveGateAndContinue(
      "session-1",
      summary([gate("g1")]),
      "g1",
      () => ({ policy: "workspace", maxSteps: 8 }),
      async () => { throw new Error("transient refreshCurrent failure"); },
    );

    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(1);
    expect(mocks.startAgent).toHaveBeenCalledTimes(1);
    expect(result.started).toBe(true);
  });

  // Sol SR-05 counterexample #1 (hook level): in useAgentActions.approveGate, if refreshCurrent throws
  // between approveWorkflowGate and startAgentRun, startAgent MUST still execute!
  it("useAgentActions.approveGate still starts the run if onApproved refreshCurrent throws", async () => {
    mocks.approveWorkflowGate.mockResolvedValue(summary([]));
    mocks.startAgent.mockResolvedValue({ sessionId: "session-1", phase: "admitted" });

    const replaceWorkflowSummary = vi.fn();
    const refreshCurrent = vi.fn()
      .mockRejectedValueOnce(new Error("transient thread read failure"))
      .mockResolvedValue(undefined);
    const setError = vi.fn();
    const setWorkspaceState = vi.fn();
    const setBusy = vi.fn();

    const { result } = renderHook(() => useAgentActions({
      selectedSessionId: "session-1",
      currentSession: baseSession,
      running: false,
      busy: false,
      workspace: "/repo",
      goal: "",
      contextPaths: [],
      contextLabel: "Context",
      quotes: [],
      quoteTarget: { workspace: "/repo", checkoutKey: "", label: "Project", id: "session-1" },
      quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" },
      clearQuotes: vi.fn(),
      runtimeKind: "local",
      getAgentConfig: () => ({ policy: "workspace", maxSteps: 8 }),
      setWorkspaceState,
      onCreated: vi.fn(),
      onReviewSent: vi.fn(),
      setGoal: vi.fn(),
      clearContextPaths: vi.fn(),
      setRuntimeKind: vi.fn(),
      setBusy,
      setError,
      stopCopy: copy.en,
      onNotice: vi.fn(),
      refreshCurrent,
      resetSessionRuntime: vi.fn(),
      workflowSummary: summary([gate("g1")]),
      replaceWorkflowSummary,
    }));

    await act(async () => {
      await result.current.approveGate("g1");
    });

    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(1);
    expect(replaceWorkflowSummary).toHaveBeenCalledWith(summary([]));
    expect(mocks.startAgent).toHaveBeenCalledTimes(1);
    expect(mocks.state).toHaveBeenCalledTimes(1);
  });

  // Sol SR-05 counterexample #2: in PulseInbox (useGateApprovals), StartOutcomeUnknown after a
  // committed approval must actively reconcile authoritative workspace/session state instead of
  // relying only on bridge.workflowSummary and potentially lost runtime events.
  it("useGateApprovals triggers authoritative workspace/session reconciliation on StartOutcomeUnknown", async () => {
    mocks.workflowSummary
      .mockResolvedValueOnce(summary([gate("g1")]))
      .mockResolvedValueOnce(summary([]));
    mocks.approveWorkflowGate.mockResolvedValue(summary([]));
    mocks.startAgent.mockRejectedValue(
      "Error: start outcome unknown: the run may have started; Core's state is read again",
    );

    const onReconcileState = vi.fn().mockResolvedValue(undefined);
    const all = sessionEntries([baseSession], new Set());
    const entries = needsYouEntries(all);

    const { result } = renderHook(() =>
      (useGateApprovals as unknown as (
        e: typeof entries,
        c: (s: Session) => { policy: "workspace"; maxSteps: number },
        r?: (sessionId: string) => Promise<void> | void,
      ) => ReturnType<typeof useGateApprovals>)(
        entries,
        () => ({ policy: "workspace", maxSteps: 8 }),
        onReconcileState,
      ),
    );

    await waitFor(() => expect(result.current.row("session-1")?.gate?.id).toBe("g1"));

    act(() => { result.current.approve("session-1"); });

    await waitFor(() => expect(result.current.row("session-1")?.failure?.unknown).toBe(true));
    expect(result.current.row("session-1")?.failure?.approved).toBe(true);
    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(1);
    expect(mocks.startAgent).toHaveBeenCalledTimes(1);
    expect(onReconcileState).toHaveBeenCalledWith("session-1");
  });

  // Remaining states of the 6-state matrix:
  // (a) approval committed + another human gate pending -> does NOT start, preserves summary.
  // (b) approval committed + start rejected -> preserves committed summary, reports start failure, no re-approve.
  // (c) approval committed + start accepted + post-start authoritative read fails -> surfaces read error, no re-approve/re-start.
  it("covers committed approval with pending gate, start rejected, and post-start authoritative read failure", async () => {
    // (a) Approval committed with another human gate pending.
    mocks.approveWorkflowGate.mockResolvedValueOnce(summary([gate("g2")]));
    const r1 = await approveGateAndContinue("session-1", summary([gate("g1"), gate("g2")]), "g1", () => ({}));
    expect(r1.started).toBe(false);
    expect(r1.phase).toBe("approval_committed");
    expect(mocks.startAgent).not.toHaveBeenCalled();

    // (b) Approval committed + start rejected.
    mocks.approveWorkflowGate.mockResolvedValueOnce(summary([]));
    mocks.startAgent.mockRejectedValueOnce(new Error("run lock held"));
    const replaceWorkflowSummary = vi.fn();
    const setError = vi.fn();
    const refreshCurrent = vi.fn().mockResolvedValue(undefined);
    const { result } = renderHook(() => useAgentActions({
      selectedSessionId: "session-1",
      currentSession: baseSession,
      running: false,
      busy: false,
      workspace: "/repo",
      goal: "",
      contextPaths: [],
      contextLabel: "Context",
      quotes: [],
      quoteTarget: { workspace: "/repo", checkoutKey: "", label: "Project", id: "session-1" },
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
      workflowSummary: summary([gate("g1")]),
      replaceWorkflowSummary,
    }));

    await act(async () => { await result.current.approveGate("g1"); });
    expect(replaceWorkflowSummary).toHaveBeenCalledWith(summary([]));
    expect(setError).toHaveBeenLastCalledWith("Error: run lock held");
    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(2); // 1 from (a) + 1 from (b)

    // (c) Approval committed + start accepted + post-start authoritative bridge.state() fails.
    mocks.approveWorkflowGate.mockResolvedValueOnce(summary([]));
    mocks.startAgent.mockResolvedValueOnce({ sessionId: "session-1", phase: "admitted" });
    mocks.state.mockRejectedValueOnce(new Error("state read timeout"));
    await act(async () => { await result.current.approveGate("g1"); });
    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(3);
    expect(mocks.startAgent).toHaveBeenCalledTimes(2);
    expect(setError).toHaveBeenLastCalledWith("Error: state read timeout");
  });
});

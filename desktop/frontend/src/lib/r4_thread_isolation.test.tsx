import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useSessionRuntimeState } from "../app/hooks/useSessionRuntimeState";
import { useGateApprovals } from "../components/sessions/useGateApprovals";
import { needsYouEntries, sessionEntries } from "../components/sessions/sessions-model";
import { ReviewWorkspace } from "../components/review/ReviewWorkspace";
import { copy } from "./i18n/app-copy";
import type { Message, Session, WorkflowGateSummary, WorkflowSummary } from "../types";

const mocks = vi.hoisted(() => ({
  getSession: vi.fn(),
  messagePage: vi.fn(),
  workflowSummary: vi.fn(),
  subagentTree: vi.fn(),
  sessionCheckpoints: vi.fn(),
  approveWorkflowGate: vi.fn(),
  startAgent: vi.fn(),
  state: vi.fn(),
  sessionGitStatus: vi.fn(),
  sessionGitDiff: vi.fn(),
  worktreeConflicts: vi.fn(),
  sessionChecks: vi.fn(),
  taskState: vi.fn(),
  inspectSessionWorktree: vi.fn(),
  worktreeHandoffPlan: vi.fn(),
}));

vi.mock("./bridge", () => ({
  bridge: mocks,
  onRuntimeEvent: () => () => {},
}));

const msg = (seq: number, content: string, sessionId = "s"): Message => ({ sessionId, seq, role: "user", json: { content } });
const gate = (id: string): WorkflowGateSummary => ({ id, type: "human", title: id, description: "" });
const wf = (id: string, gates: WorkflowGateSummary[] = []): WorkflowSummary => ({
  id,
  title: id,
  currentAction: "",
  currentTitle: "",
  terminal: false,
  status: gates.length ? "waiting_gate" : "running",
  canFinish: false,
  pendingGates: gates,
  revision: "rev-1",
});
const row = (id: string, status = "waiting_gate"): Session => ({
  id,
  goal: id,
  status,
  createdAt: "2026-12-03T00:00:00Z",
  updatedAt: "2026-12-03T00:00:00Z",
});

beforeEach(() => {
  vi.resetAllMocks();
  mocks.getSession.mockImplementation(async (id: string) => row(id));
  mocks.messagePage.mockResolvedValue({ messages: [], hasMore: false });
  mocks.workflowSummary.mockResolvedValue(null);
  mocks.subagentTree.mockResolvedValue({ nodes: [], incomplete: false });
  mocks.sessionCheckpoints.mockResolvedValue([]);
  mocks.state.mockResolvedValue({ workspace: "/a", sessions: [], activeRuns: [] });
  mocks.sessionGitStatus.mockResolvedValue({ branch: "main", files: [{ path: "src/a.ts", index: " ", worktree: "M" }] });
  mocks.sessionGitDiff.mockResolvedValue({ path: "src/a.ts", content: "--- a/src/a.ts\n+++ b/src/a.ts\n@@ -1 +1 @@\n-a\n+b\n", bytes: 40, truncated: false });
  mocks.worktreeConflicts.mockResolvedValue({ conflicts: [], incomplete: false });
  mocks.sessionChecks.mockResolvedValue({ env: { head: "abc" }, checks: [] });
  mocks.taskState.mockResolvedValue({ state: { tasks: [], resolution: { state: "done" } } });
  mocks.inspectSessionWorktree.mockResolvedValue({ sessionId: "s1", runtime: { kind: "local" } });
});

describe("R4 Workpack B (R3-SOL-02) — Per-Domain Workspace/Session/Generation Thread Data Isolation", () => {
  it("never displays A's transcript in B when B workflow succeeds and B messagePage fails", async () => {
    const textA = msg(1, "A-only secret transcript");
    const summaryB = wf("workflow-B");
    mocks.messagePage.mockImplementation(async (id: string) => {
      if (id === "B") throw new Error("B history unavailable");
      return { messages: [textA], hasMore: false };
    });
    mocks.workflowSummary.mockImplementation(async (id: string) => (id === "B" ? summaryB : wf("workflow-A")));

    const { result, rerender } = renderHook(
      ({ id }) => useSessionRuntimeState({ selectedSessionId: id, setWorkspaceState: vi.fn(), setError: vi.fn() }),
      { initialProps: { id: "A" } },
    );
    await waitFor(() => expect(result.current.messages).toEqual([textA]));
    expect(result.current.workflowSummary?.id).toBe("workflow-A");

    rerender({ id: "B" });
    expect(result.current.messages).toEqual([]);
    await waitFor(() => expect(result.current.workflowSummary).toEqual(summaryB));
    expect(result.current.messages).toEqual([]);

    await act(async () => {
      await expect(result.current.refreshCurrent("B")).rejects.toThrow("B history unavailable");
    });
    expect(result.current.workflowSummary).toEqual(summaryB);
    expect(result.current.messages).toEqual([]);
  });

  it("isolates identical sessionId across Workspace A and Workspace B even when B messagePage fails", async () => {
    const textA = msg(1, "Workspace A transcript");
    const summaryB = wf("wf-ws-B");
    let currentWs = "/ws-a";
    mocks.messagePage.mockImplementation(async () => {
      if (currentWs === "/ws-b") throw new Error("ws-b messages failed");
      return { messages: [textA], hasMore: false };
    });
    mocks.workflowSummary.mockImplementation(async () => (currentWs === "/ws-b" ? summaryB : wf("wf-ws-A")));

    const { result, rerender } = renderHook(
      ({ ws, gen }) =>
        useSessionRuntimeState({
          selectedSessionId: "shared-session-id",
          workspace: ws,
          workspaceGeneration: gen,
          setWorkspaceState: vi.fn(),
          setError: vi.fn(),
        } as Parameters<typeof useSessionRuntimeState>[0]),
      { initialProps: { ws: "/ws-a", gen: 1 } },
    );
    await waitFor(() => expect(result.current.messages).toEqual([textA]));

    currentWs = "/ws-b";
    rerender({ ws: "/ws-b", gen: 2 });
    expect(result.current.messages).toEqual([]);
    await waitFor(() => expect(result.current.workflowSummary).toEqual(summaryB));
    expect(result.current.messages).toEqual([]);

    await act(async () => {
      await expect(result.current.refreshCurrent("shared-session-id")).rejects.toThrow("ws-b messages failed");
    });
    expect(result.current.workflowSummary).toEqual(summaryB);
    expect(result.current.messages).toEqual([]);
  });

  it("blocks late A(epoch 1) callbacks from overwriting fresh A(epoch 3) after A -> B -> A", async () => {
    const oldADeferred = Promise.withResolvers<{ messages: Message[]; hasMore: boolean }>();
    const freshA = msg(2, "fresh A after reopen");
    let callCount = 0;
    mocks.messagePage.mockImplementation(async (id: string) => {
      callCount += 1;
      if (id === "A" && callCount === 1) return oldADeferred.promise;
      if (id === "A") return { messages: [freshA], hasMore: false };
      return { messages: [msg(1, "B message")], hasMore: false };
    });

    const { result, rerender } = renderHook(
      ({ id }) => useSessionRuntimeState({ selectedSessionId: id, setWorkspaceState: vi.fn(), setError: vi.fn() }),
      { initialProps: { id: "A" } },
    );
    rerender({ id: "B" });
    rerender({ id: "A" });
    await waitFor(() => expect(result.current.messages).toEqual([freshA]));

    // Late A(epoch 1) callback resolves AFTER fresh A(epoch 3) loaded -> must NOT overwrite!
    await act(async () => {
      oldADeferred.resolve({ messages: [msg(1, "stale old A")], hasMore: false });
      await oldADeferred.promise;
    });
    expect(result.current.messages).toEqual([freshA]);
  });

  it("isolates useGateApprovals across workspace switches with identical sessionId", async () => {
    const readA = Promise.withResolvers<WorkflowSummary>();
    const readB = Promise.withResolvers<WorkflowSummary>();
    mocks.workflowSummary
      .mockReturnValueOnce(readA.promise)
      .mockReturnValueOnce(readB.promise);

    const entriesA = needsYouEntries(sessionEntries([row("shared-id")], new Set()));
    const entriesB = needsYouEntries(sessionEntries([row("shared-id")], new Set()));

    const { result, rerender } = renderHook(
      ({ entries, ws, gen }) =>
        (useGateApprovals as unknown as (
          e: typeof entriesA,
          c: (s: Session) => { policy: "workspace"; maxSteps: number },
          r?: (id: string) => void,
          w?: string,
          g?: number,
        ) => ReturnType<typeof useGateApprovals>)(entries, () => ({ policy: "workspace", maxSteps: 8 }), undefined, ws, gen),
      { initialProps: { entries: entriesA, ws: "/ws-a", gen: 1 } },
    );

    // Switch to workspace B with the SAME sessionId before workspace A's summary resolves!
    rerender({ entries: entriesB, ws: "/ws-b", gen: 2 });
    await act(async () => {
      readB.resolve(wf("wf-B", [gate("gate-B")]));
      await readB.promise;
    });
    expect(result.current.row("shared-id")?.gate?.id).toBe("gate-B");

    // Late workspace A summary resolves -> MUST NOT overwrite workspace B's gate-B!
    await act(async () => {
      readA.resolve(wf("wf-A", [gate("gate-A")]));
      await readA.promise;
    });
    expect(result.current.row("shared-id")?.gate?.id).toBe("gate-B");
  });

  it("R3-SOL-O1: ReviewWorkspace isolates drafts per thread and ignores late send receipt from departed thread", async () => {
    const sendA = Promise.withResolvers<{ status: "sent" }>();
    const onSendInstruction = vi.fn().mockReturnValueOnce(sendA.promise);

    const view = render(
      <ReviewWorkspace
        sessionId="thread-A"
        sessionStatus="completed"
        runtime={{ kind: "local", path: "/repo" }}
        agentBusy={false}
        agentRunning={false}
        onSendInstruction={onSendInstruction}
        labels={copy.en}
      />,
    );

    const boxA = await screen.findByLabelText(copy.en.reviewInstruction);
    fireEvent.change(boxA, { target: { value: "Thread A feedback" } });
    fireEvent.click(screen.getByRole("button", { name: copy.en.sendToAgent }));

    // Switch to thread B while thread A's send is still in flight, and type B's own draft!
    view.rerender(
      <ReviewWorkspace
        sessionId="thread-B"
        sessionStatus="completed"
        runtime={{ kind: "local", path: "/repo" }}
        agentBusy={false}
        agentRunning={false}
        onSendInstruction={onSendInstruction}
        labels={copy.en}
      />,
    );
    const boxB = await screen.findByLabelText(copy.en.reviewInstruction);
    expect((boxB as HTMLTextAreaElement).value).toBe("");
    fireEvent.change(boxB, { target: { value: "Thread B precious draft" } });

    // Thread A's send resolves "sent" -> MUST NOT clear Thread B's draft!
    await act(async () => {
      sendA.resolve({ status: "sent" });
      await sendA.promise;
    });
    expect((boxB as HTMLTextAreaElement).value).toBe("Thread B precious draft");
  });
});

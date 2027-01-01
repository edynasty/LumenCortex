import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useSessionRuntimeState } from "./useSessionRuntimeState";
import { invalidateSession } from "../../lib/session-invalidation";

const mocks = vi.hoisted(() => ({
  messagePage: vi.fn(),
  workflowSummary: vi.fn(),
  subagentTree: vi.fn(),
  sessionCheckpoints: vi.fn(),
  getSession: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
}));

const page = {
  messages: [{ sessionId: "session-1", seq: 4, role: "assistant", json: { content: "ready" } }],
};

describe("useSessionRuntimeState", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
    mocks.messagePage.mockResolvedValue(page);
    mocks.workflowSummary.mockResolvedValue({ currentAction: "verify" });
    mocks.subagentTree.mockResolvedValue({ nodes: [], incomplete: false });
    mocks.sessionCheckpoints.mockResolvedValue([]);
    mocks.getSession.mockResolvedValue({
      id: "session-1",
      status: "running",
      goal: "test",
    });
  });

  it("shows the initial transcript without waiting for workflow, subagents or checkpoints", async () => {
    const workflow = deferred<{ status: string }>();
    const agents = deferred<{ nodes: []; incomplete: boolean }>();
    const checkpoints = deferred<{ id: string }[]>();
    mocks.workflowSummary.mockReturnValueOnce(workflow.promise);
    mocks.subagentTree.mockReturnValueOnce(agents.promise);
    mocks.sessionCheckpoints.mockReturnValueOnce(checkpoints.promise);
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    expect(result.current.sliceStatus).toEqual({ messages: "ready", workflow: "idle", subagents: "idle", checkpoints: "idle" });
    await act(async () => workflow.resolve({ status: "waiting_gate" }));
    expect(result.current.workflowSummary?.status).toBe("waiting_gate");
    await act(async () => agents.resolve({ nodes: [], incomplete: true }));
    expect(result.current.subagentsIncomplete).toBe(true);
    expect(result.current.loadingCheckpoints).toBe(true);
    await act(async () => checkpoints.resolve([{ id: "saved" }]));
    expect(result.current.checkpoints).toEqual([{ id: "saved" }]);
  });

  it("ignores the discarded StrictMode effects while the replacement reads are pending", async () => {
    const activePage = deferred<typeof page>();
    const activeCheckpoints = deferred<[]>();
    mocks.messagePage.mockResolvedValueOnce(page).mockReturnValueOnce(activePage.promise);
    mocks.sessionCheckpoints.mockRejectedValueOnce("PERMISSION_DENIED: obsolete").mockReturnValueOnce(activeCheckpoints.promise);
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }), { reactStrictMode: true });
    await waitFor(() => expect(result.current.sliceStatus.workflow).toBe("ready"));
    expect(result.current.sliceStatus.messages).toBe("idle");
    expect(result.current.checkpointError).toBeUndefined();
    expect(result.current.loadingCheckpoints).toBe(true);
    await act(async () => {
      activePage.resolve({ messages: [] });
      activeCheckpoints.resolve([]);
    });
    expect(result.current.messages).toEqual([]);
    expect(result.current.sliceStatus.messages).toBe("ready");
    expect(result.current.sliceStatus.checkpoints).toBe("ready");
  });

  it("publishes refresh domains immediately but waits for every read and rejects in request order", async () => {
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    const session = deferred<never>();
    const checkpoints = deferred<[]>();
    const fresh = [{ ...page.messages[0], seq: 6 }];
    mocks.getSession.mockReturnValueOnce(session.promise);
    mocks.messagePage.mockResolvedValueOnce({ messages: fresh });
    mocks.workflowSummary.mockRejectedValueOnce(new Error("workflow unavailable"));
    mocks.subagentTree.mockResolvedValueOnce({ nodes: [{ id: "child" }], incomplete: false });
    mocks.sessionCheckpoints.mockReturnValueOnce(checkpoints.promise);
    const settled = vi.fn();
    await act(async () => {
      void result.current.refreshCurrent().then(() => settled(null), settled);
    });
    expect(result.current.messages).toEqual(fresh);
    expect(result.current.sliceStatus.workflow).toBe("error");
    expect(result.current.workflowSummary).toBeNull();
    expect(result.current.subagents).toEqual([{ id: "child" }]);
    const failure = new Error("session unavailable");
    await act(async () => session.reject(failure));
    expect(settled).not.toHaveBeenCalled();
    await act(async () => checkpoints.resolve([]));
    expect(settled).toHaveBeenCalledWith(failure);
  });

  it("keeps a refresh of another session out of the selected thread and skips a late workspace patch after unmount", async () => {
    const setWorkspaceState = vi.fn();
    const { result, unmount } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState, setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    const session = deferred<{ id: string }>();
    mocks.getSession.mockReturnValueOnce(session.promise);
    mocks.messagePage.mockResolvedValueOnce({ messages: [] });
    mocks.workflowSummary.mockResolvedValueOnce(null);
    mocks.subagentTree.mockResolvedValueOnce({ nodes: [{ id: "unrelated" }], incomplete: false });
    mocks.sessionCheckpoints.mockResolvedValueOnce([{ id: "unrelated" }]);
    let refresh: Promise<void>;
    await act(async () => { refresh = result.current.refreshCurrent("session-2"); });
    expect(result.current.messages).toEqual(page.messages);
    expect(result.current.workflowSummary?.currentAction).toBe("verify");
    expect(result.current.subagents).toEqual([]);
    expect(result.current.checkpoints).toEqual([]);
    unmount();
    await act(async () => {
      session.resolve({ id: "session-2" });
      await refresh;
    });
    expect(setWorkspaceState).not.toHaveBeenCalled();
  });

  it("updates the tail and workflow independently without letting an older summary replace a fresh one", async () => {
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    const slowSummary = deferred<{ status: string }>();
    const slowPage = deferred<typeof page>();
    const fresh = { ...page.messages[0], seq: 5 };
    mocks.messagePage.mockResolvedValueOnce({ messages: [fresh] }).mockReturnValueOnce(slowPage.promise);
    mocks.workflowSummary.mockReturnValueOnce(slowSummary.promise).mockResolvedValueOnce({ status: "waiting_gate" });
    await act(async () => invalidateSession("session-1"));
    expect(result.current.messages).toEqual([...page.messages, fresh]);
    await act(async () => invalidateSession("session-1"));
    expect(result.current.workflowSummary?.status).toBe("waiting_gate");
    await act(async () => {
      slowSummary.resolve({ status: "obsolete" });
      slowPage.reject(new Error("offline"));
    });
    expect(result.current.workflowSummary?.status).toBe("waiting_gate");
    expect(result.current.messages).toEqual([...page.messages, fresh]);
  });

  it("keeps the recovered final reply when pagination finishes before the tail", async () => {
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    const tail = deferred<typeof page>();
    const older = { ...page.messages[0], seq: 3 };
    const final = { ...page.messages[0], seq: 5, json: { content: "finished" } };
    mocks.messagePage.mockReturnValueOnce(tail.promise).mockResolvedValueOnce({ messages: [older] });
    act(() => invalidateSession("session-1"));
    await act(async () => result.current.loadOlder());
    expect(result.current.messages[0]).toEqual(older);
    await act(async () => tail.resolve({ messages: [...page.messages, final] }));
    expect(result.current.messages).toEqual([older, ...page.messages, final]);
    expect(result.current.atLatest).toBe(true);
  });

  it("leaves the missing rows reachable after a watch outage longer than a page", async () => {
    const rows = Array.from({ length: 201 }, (_, seq) => ({ ...page.messages[0], seq }));
    mocks.messagePage.mockResolvedValueOnce({ messages: rows.slice(0, 100) })
      .mockResolvedValueOnce({ messages: rows.slice(101) })
      .mockImplementation(async (_id, before, limit) => ({ messages: rows.slice(Math.max(0, before - limit), before) }));
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages.at(-1)?.seq).toBe(99));
    await act(async () => invalidateSession("session-1"));
    expect(result.current.messages[0].seq).toBe(101);
    await act(async () => result.current.loadOlder());
    await act(async () => result.current.loadOlder());
    expect(result.current.messages).toEqual(rows);
  });

  it("refreshes external transcripts from durable messages without reading native workflow or delegation state", async () => {
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", external: true, setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    mocks.messagePage.mockResolvedValue({ messages: [{ ...page.messages[0], seq: 5, displayThought: "approved" }] });
    await act(async () => result.current.refreshCurrent());
    expect(result.current.messages[0].displayThought).toBe("approved");
    expect(mocks.workflowSummary).not.toHaveBeenCalled();
    expect(mocks.subagentTree).not.toHaveBeenCalled();
    expect(mocks.sessionCheckpoints).not.toHaveBeenCalled();
  });

  it("refreshes another surface's transcript when the new user turn arrives", async () => {
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", external: true, setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    const user = { sessionId: "session-1", seq: 5, role: "user", json: { content: "another turn" } };
    mocks.messagePage.mockResolvedValue({ messages: [...page.messages, user] });
    await act(async () => result.current.handleRuntimeEvent({
      seq: 2, type: "session.message", sessionId: "session-1", at: "2026-09-22T03:00:01Z", data: { role: "user", seq: 5 },
    }));
    expect(result.current.messages.at(-1)).toEqual(user);
    expect(mocks.workflowSummary).not.toHaveBeenCalled();
  });

  it.each(["invalidation", "run.stopped"])("recovers a missed tool result and gate after %s", async (type) => {
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toEqual(page.messages));
    const tool = { sessionId: "session-1", seq: 5, role: "tool", json: { content: "thread read" } };
    mocks.messagePage.mockResolvedValue({ messages: [...page.messages, tool] });
    mocks.workflowSummary.mockResolvedValue({ status: "waiting_gate" });
    await act(async () => {
      if (type === "invalidation") invalidateSession("session-1");
      else result.current.handleRuntimeEvent({ type, seq: 2, sessionId: "session-1", at: "2026-09-22T03:00:01Z" });
    });
    expect(result.current.messages.at(-1)).toEqual(tool);
    expect(result.current.workflowSummary).toEqual({ status: "waiting_gate" });
  });

  it("loads bounded runtime state for the selected session", async () => {
    const setWorkspaceState = vi.fn();
    const setError = vi.fn();
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1",
      setWorkspaceState,
      setError,
    }));

    await waitFor(() => expect(result.current.messages).toHaveLength(1));

    expect(mocks.messagePage).toHaveBeenCalledWith("session-1", -1, 100);
    expect(mocks.workflowSummary).toHaveBeenCalledWith("session-1");
    expect(mocks.subagentTree).toHaveBeenCalledWith("session-1");
    expect(mocks.sessionCheckpoints).toHaveBeenCalledWith("session-1", 20);
    expect(result.current.atLatest).toBe(true);
  });

  it("refreshes timeline and subagent state from runtime events", async () => {
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1",
      setWorkspaceState: vi.fn(),
      setError: vi.fn(),
    }));

    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    mocks.messagePage.mockClear();
    mocks.workflowSummary.mockClear();
    mocks.subagentTree.mockClear();
    mocks.sessionCheckpoints.mockClear();

    act(() => {
      result.current.handleRuntimeEvent({
        seq: 1,
        type: "tool.end",
        sessionId: "session-1",
        at: "2026-09-22T03:00:00Z",
        data: {},
      });
      result.current.handleRuntimeEvent({
        seq: 2,
        type: "subagent.spawned",
        sessionId: "session-1",
        at: "2026-09-22T03:00:01Z",
        data: {},
      });
    });

    await waitFor(() => expect(mocks.messagePage).toHaveBeenCalledWith("session-1", -1, 100));
    await waitFor(() => expect(mocks.subagentTree).toHaveBeenCalledWith("session-1"));
    expect(mocks.workflowSummary).toHaveBeenCalledWith("session-1");
    expect(mocks.sessionCheckpoints).toHaveBeenCalledWith("session-1", 20);
  });

  it("keeps this thread's checkpoints through repeated read failures and heals on the next event", async () => {
    const saved = [{ id: "saved" }];
    mocks.sessionCheckpoints.mockResolvedValueOnce(saved);
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.checkpoints).toEqual(saved));
    const refresh = (seq: number) => act(async () => {
      result.current.handleRuntimeEvent({ seq, type: "subagent.event", sessionId: "session-1", at: "2026-09-22T03:00:00Z", data: {} });
    });
    for (const seq of [1, 2]) {
      mocks.sessionCheckpoints.mockRejectedValueOnce(new Error("temporarily unavailable"));
      await refresh(seq);
      expect(result.current.sliceStatus.checkpoints).toBe("error");
      expect(result.current.checkpoints).toEqual(saved);
    }
    await refresh(3);
    expect(result.current.sliceStatus.checkpoints).toBe("ready");
    expect(result.current.checkpoints).toEqual([]);
  });

  it.each(["NOT_FOUND: missing", new Error("PERMISSION_DENIED: revoked"), { code: "PRECONDITION_FAILED" }])(
    "forgets an old checkpoint when access is refused: %s", async (reason) => {
      mocks.sessionCheckpoints.mockResolvedValueOnce([{ id: "private" }]);
      const { result } = renderHook(() => useSessionRuntimeState({
        selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
      }));
      await waitFor(() => expect(result.current.checkpoints).toHaveLength(1));
      mocks.sessionCheckpoints.mockRejectedValueOnce(reason);
      await act(async () => {
        result.current.handleRuntimeEvent({
          seq: 1, type: "subagent.event", sessionId: "session-1", at: "2026-09-22T03:00:00Z", data: {},
        });
      });
      expect(result.current.sliceStatus.checkpoints).toBe("error");
      expect(result.current.checkpoints).toEqual([]);
    },
  );

  async function checkpointRace() {
    const saved = [{ id: "saved" }];
    mocks.sessionCheckpoints.mockResolvedValueOnce(saved);
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.checkpoints).toEqual(saved));

    function start() {
      const read = deferred<typeof saved>();
      mocks.sessionCheckpoints.mockReturnValueOnce(read.promise);
      let done: Promise<void>;
      act(() => { done = result.current.refreshCurrent(); });
      return {
        reject: (error: Error) => act(async () => {
          read.reject(error);
          await expect(done).rejects.toBe(error);
        }),
        resolve: (rows: typeof saved) => act(async () => {
          read.resolve(rows);
          await done;
        }),
      };
    }
    return { result, saved, older: start(), newer: start() };
  }

  it("applies a late refusal even after the newer attempt timed out", async () => {
    const { result, saved, older, newer } = await checkpointRace();
    await newer.reject(new Error("timeout"));
    expect(result.current.checkpoints).toEqual(saved);
    expect(result.current.loadingCheckpoints).toBe(false);
    const refusal = new Error("PERMISSION_DENIED: revoked");
    await older.reject(refusal);
    expect(result.current.checkpoints).toEqual([]);
    expect(result.current.checkpointError).toBe(refusal);
    expect(result.current.loadingCheckpoints).toBe(false);
  });

  it("clears on refusal without ending the newer attempt or restoring data on its failure", async () => {
    const { result, older, newer } = await checkpointRace();
    await older.reject(new Error("PERMISSION_DENIED: revoked"));
    expect(result.current.checkpoints).toEqual([]);
    expect(result.current.loadingCheckpoints).toBe(true);
    const timeout = new Error("timeout");
    await newer.reject(timeout);
    expect(result.current.checkpoints).toEqual([]);
    expect(result.current.checkpointError).toBe(timeout);
    expect(result.current.loadingCheckpoints).toBe(false);
  });

  it("does not revive a revoked snapshot when an older success arrives last", async () => {
    const { result, older, newer } = await checkpointRace();
    const refusal = new Error("PERMISSION_DENIED: revoked");
    await newer.reject(refusal);
    await older.resolve([{ id: "stale" }]);
    expect(result.current.checkpoints).toEqual([]);
    expect(result.current.checkpointError).toBe(refusal);
  });

  it("keeps a newly authorized snapshot when an older refusal arrives last", async () => {
    const { result, older, newer } = await checkpointRace();
    const fresh = [{ id: "reauthorized" }];
    await newer.resolve(fresh);
    await older.reject(new Error("PERMISSION_DENIED: stale"));
    expect(result.current.checkpoints).toEqual(fresh);
    expect(result.current.sliceStatus.checkpoints).toBe("ready");
    expect(result.current.checkpointError).toBeUndefined();
  });

  it("ignores an older success as soon as a newer read starts", async () => {
    const { result, saved, older, newer } = await checkpointRace();
    await older.resolve([{ id: "stale" }]);
    expect(result.current.checkpoints).toEqual(saved);
    expect(result.current.loadingCheckpoints).toBe(true);
    await newer.reject(new Error("unavailable"));
    expect(result.current.checkpoints).toEqual(saved);
  });

  it("honors a refusal before a slow message page and across a newer event refresh", async () => {
    mocks.sessionCheckpoints.mockResolvedValueOnce([{ id: "private" }]);
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.checkpoints).toHaveLength(1));
    const slow = deferred<typeof page>();
    const read = deferred<[]>();
    mocks.messagePage.mockReturnValueOnce(slow.promise);
    mocks.sessionCheckpoints.mockReturnValueOnce(read.promise).mockRejectedValueOnce(new Error("timeout"));
    let done: Promise<void>;
    await act(async () => {
      done = result.current.refreshCurrent();
      result.current.handleRuntimeEvent({ seq: 1, type: "subagent.event", sessionId: "session-1", at: "2026-09-22T03:00:00Z", data: {} });
    });
    expect(result.current.checkpoints).toHaveLength(1);
    const refusal = new Error("PERMISSION_DENIED: revoked");
    await act(async () => read.reject(refusal));
    expect(result.current.checkpoints).toEqual([]);
    await act(async () => {
      slow.resolve(page);
      await expect(done).rejects.toBe(refusal);
    });
  });

  it("does not send a dirty trailing checkpoint read after unmount", async () => {
    const pending = deferred<[]>();
    const { result, unmount } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.sliceStatus.checkpoints).toBe("ready"));
    mocks.sessionCheckpoints.mockClear().mockReturnValueOnce(pending.promise);
    act(() => {
      for (const seq of [1, 2]) result.current.handleRuntimeEvent({
        seq, type: "subagent.event", sessionId: "session-1", at: "2026-09-22T03:00:00Z", data: {},
      });
    });
    unmount();
    await act(async () => pending.resolve([]));
    expect(mocks.sessionCheckpoints).toHaveBeenCalledTimes(1);
  });

  it("coalesces subagent refresh events and performs one trailing pass", async () => {
    const pending = deferred<{ nodes: []; incomplete: boolean }>();
    const { result } = renderHook(() => useSessionRuntimeState({
      selectedSessionId: "session-1", setWorkspaceState: vi.fn(), setError: vi.fn(),
    }));
    await waitFor(() => expect(result.current.messages).toHaveLength(1));
    mocks.subagentTree.mockClear();
    mocks.sessionCheckpoints.mockClear();
    mocks.subagentTree.mockReturnValueOnce(pending.promise).mockResolvedValue({ nodes: [], incomplete: false });
    act(() => {
      for (const seq of [1, 2, 3]) result.current.handleRuntimeEvent({
        seq, type: "subagent.event", sessionId: "session-1", at: "2026-09-22T03:00:00Z", data: {},
      });
    });
    expect(mocks.subagentTree).toHaveBeenCalledTimes(1);
    await act(async () => pending.resolve({ nodes: [], incomplete: false }));
    await waitFor(() => expect(mocks.subagentTree).toHaveBeenCalledTimes(2));
    expect(mocks.sessionCheckpoints).toHaveBeenCalledTimes(2);
  });

  it("shows no messages of the previous thread while the newly selected one loads", async () => {
    const pageB = { messages: [{ sessionId: "session-2", seq: 9, role: "assistant", json: { content: "thread B" } }] };
    let resolveB: (value: typeof pageB) => void = () => undefined;
    const { result, rerender } = renderHook(
      ({ selectedSessionId }) => useSessionRuntimeState({ selectedSessionId, setWorkspaceState: vi.fn(), setError: vi.fn() }),
      { initialProps: { selectedSessionId: "session-1" } },
    );
    await waitFor(() => expect(result.current.messages).toHaveLength(1));

    mocks.messagePage.mockImplementation((sessionId: string) =>
      sessionId === "session-2" ? new Promise((resolve) => { resolveB = resolve; }) : Promise.resolve(page),
    );
    rerender({ selectedSessionId: "session-2" });
    expect(result.current.messages).toEqual([]);
    expect(result.current.workflowSummary).toBeNull();

    await act(async () => {
      resolveB(pageB);
    });
    await waitFor(() => expect(result.current.messages).toEqual(pageB.messages));
  });
});

function deferred<T>() {
  return Promise.withResolvers<T>();
}

describe("useSessionRuntimeState across a thread switch", () => {
  const pageA = { messages: [{ sessionId: "session-1", seq: 4, role: "assistant", json: { content: "A latest" } }] };
  const olderA = { messages: [{ sessionId: "session-1", seq: 2, role: "user", json: { content: "A older" } }] };
  const pageB = { messages: [{ sessionId: "session-2", seq: 9, role: "assistant", json: { content: "B" } }] };

  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
    mocks.workflowSummary.mockResolvedValue({ currentAction: "verify" });
    mocks.subagentTree.mockResolvedValue({ nodes: [], incomplete: false });
    mocks.sessionCheckpoints.mockResolvedValue([]);
    mocks.getSession.mockImplementation(async (id: string) => ({ id, status: "completed", goal: id }));
  });

  // Loads thread A, then leaves A's read in flight for `pending` and gives B its own page.
  async function arrange(pending: ReturnType<typeof deferred<typeof pageA>>) {
    mocks.messagePage.mockResolvedValue(pageA);
    const setError = vi.fn();
    const hook = renderHook(
      ({ selectedSessionId }) => useSessionRuntimeState({ selectedSessionId, setWorkspaceState: vi.fn(), setError }),
      { initialProps: { selectedSessionId: "session-1" } },
    );
    await waitFor(() => expect(hook.result.current.messages).toHaveLength(1));
    mocks.messagePage.mockImplementation((sessionId: string) =>
      sessionId === "session-1" ? pending.promise : Promise.resolve(pageB),
    );
    return { ...hook, setError };
  }

  it("never revives a failed transcript with a delayed history page", async () => {
    const pending = deferred<typeof pageA>();
    const { result } = await arrange(pending);
    let older: Promise<void>;
    act(() => { older = result.current.loadOlder(); });
    const failure = new Error("new page unavailable");
    mocks.messagePage.mockRejectedValueOnce(failure);
    await act(async () => { await expect(result.current.refreshCurrent()).rejects.toBe(failure); });
    expect(result.current.sliceStatus.messages).toBe("error");
    expect(result.current.loadingOlder).toBe(false);
    await act(async () => {
      pending.resolve(olderA);
      await older;
    });
    expect(result.current.messages).toEqual([]);
    expect(result.current.sliceStatus.messages).toBe("error");
  });

  it("does not prepend superseded history after jumping to the latest page", async () => {
    const pending = deferred<typeof pageA>();
    const { result } = await arrange(pending);
    let older: Promise<void>;
    act(() => { older = result.current.loadOlder(); });
    const latest = { messages: [{ ...pageA.messages[0], seq: 10 }] };
    mocks.messagePage.mockResolvedValueOnce(latest);
    await act(async () => result.current.jumpToLatest());
    await act(async () => {
      pending.resolve(olderA);
      await older;
    });
    expect(result.current.messages).toEqual(latest.messages);
    expect(result.current.atLatest).toBe(true);
    expect(result.current.loadingOlder).toBe(false);
  });

  it("keeps the jump spinner and reports only the current failure when pagination overlaps", async () => {
    const pending = deferred<typeof pageA>();
    const jump = deferred<typeof pageA>();
    const { result, setError } = await arrange(pending);
    let older: Promise<void>;
    let latest: Promise<void>;
    act(() => {
      older = result.current.loadOlder();
      mocks.messagePage.mockReturnValueOnce(jump.promise);
      latest = result.current.jumpToLatest();
    });
    await act(async () => {
      pending.reject(new Error("obsolete history error"));
      await older;
    });
    expect(result.current.loadingOlder).toBe(true);
    expect(setError).not.toHaveBeenCalled();
    await act(async () => {
      jump.reject(new Error("cannot jump"));
      await latest;
    });
    expect(result.current.loadingOlder).toBe(false);
    expect(setError).toHaveBeenCalledWith("Error: cannot jump");
    expect(result.current.messages).toEqual(pageA.messages);
  });

  it("keeps the new thread's messages when a refresh of the previous thread resolves late", async () => {
    const pending = deferred<typeof pageA>();
    const { result, rerender } = await arrange(pending);
    let refresh: Promise<void> = Promise.resolve();
    act(() => {
      refresh = result.current.refreshCurrent("session-1");
    });

    rerender({ selectedSessionId: "session-2" });
    await waitFor(() => expect(result.current.messages).toEqual(pageB.messages));

    await act(async () => {
      pending.resolve(pageA);
      await refresh;
    });
    expect(result.current.messages).toEqual(pageB.messages);
    expect(result.current.workflowSummary).toEqual({ currentAction: "verify" });
  });

  it("does not merge an older page of the previous thread into the new one", async () => {
    const pending = deferred<typeof pageA>();
    const { result, rerender } = await arrange(pending);
    let older: Promise<void> = Promise.resolve();
    act(() => {
      older = result.current.loadOlder();
    });
    expect(result.current.loadingOlder).toBe(true);

    rerender({ selectedSessionId: "session-2" });
    await waitFor(() => expect(result.current.messages).toEqual(pageB.messages));
    expect(result.current.loadingOlder).toBe(false);

    await act(async () => {
      pending.resolve(olderA);
      await older;
    });
    expect(result.current.messages).toEqual(pageB.messages);
    expect(result.current.loadingOlder).toBe(false);
  });

  it("does not replace the new thread's messages with the previous thread's latest page", async () => {
    const pending = deferred<typeof pageA>();
    const { result, rerender } = await arrange(pending);
    let jump: Promise<void> = Promise.resolve();
    act(() => {
      jump = result.current.jumpToLatest();
    });

    rerender({ selectedSessionId: "session-2" });
    await waitFor(() => expect(result.current.messages).toEqual(pageB.messages));

    await act(async () => {
      pending.resolve({ messages: [{ sessionId: "session-1", seq: 7, role: "assistant", json: { content: "A jump" } }] });
      await jump;
    });
    expect(result.current.messages).toEqual(pageB.messages);
    expect(result.current.loadingOlder).toBe(false);
  });
});

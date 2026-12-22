import type { FormEvent } from "react";
import type { Session } from "../../types";
import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { pausePlan, setPauseNext, setPausePoints } from "../../lib/agent-pause-points";
import { useSessionMaintenanceActions } from "./useSessionMaintenanceActions";

const mocks = vi.hoisted(() => ({
  runShell: vi.fn(),
  state: vi.fn(),
  updateSessionUI: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
}));

/** Core accepted the presentation write and the row read after it is `row`. */
function accepted(row: Session) {
  return { sessionId: row.id, written: true, session: row };
}

const session: Session = {
  id: "session-1",
  createdAt: "2026-09-22T03:00:00Z",
  updatedAt: "2026-09-22T03:00:00Z",
  status: "completed",
  goal: "task",
  runtime: { kind: "local" },
};

function setup(overrides: Partial<Parameters<typeof useSessionMaintenanceActions>[0]> = {}) {
  const setWorkspaceState = vi.fn();
  const closeSessionTabs = vi.fn();
  const setBusy = vi.fn();
  const setError = vi.fn();
  const setWorktreeCleanupTarget = vi.fn();
  const refreshCurrent = vi.fn().mockResolvedValue(undefined);
  const resetSessionRuntime = vi.fn();

  const options: Omit<Parameters<typeof useSessionMaintenanceActions>[0], "workspace"> = {
    selectedSessionId: "session-1",
    busy: false,
    command: " git status --short ",
    setWorkspaceState,
    closeSessionTabs,
    setBusy,
    setError,
    setWorktreeCleanupTarget,
    refreshCurrent,
    resetSessionRuntime,
    ...overrides,
  };
  // The project is a prop: a test switches it mid-call the way App does when another project opens.
  const hook = renderHook(
    (props: { workspace: string }) => useSessionMaintenanceActions({ ...options, workspace: props.workspace }),
    { initialProps: { workspace: "/repo" } },
  );
  return {
    ...hook,
    spies: {
      setWorkspaceState,
      closeSessionTabs,
      setBusy,
      setError,
      setWorktreeCleanupTarget,
      refreshCurrent,
      resetSessionRuntime,
    },
  };
}

describe("useSessionMaintenanceActions", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
    localStorage.removeItem("lcx-agent-debug");
    mocks.state.mockResolvedValue({
      workspace: "/repo",
      sessions: [session],
      activeRuns: [],
    });
  });

  it("runs a trimmed shell command in the session it is given (the inspector's subject) and refreshes it", async () => {
    mocks.runShell.mockResolvedValue({ exitCode: 0 });
    // The thread in front is session-1; a pinned inspector names session-2.
    const { result, spies } = setup();

    // runShell reads only preventDefault from the submit event.
    const submit = { preventDefault: vi.fn() } as unknown as FormEvent<HTMLFormElement>;
    await act(async () => {
      await result.current.runShell(submit, "session-2");
    });

    expect(mocks.runShell).toHaveBeenCalledWith("session-2", "git status --short");
    expect(spies.refreshCurrent).toHaveBeenCalledWith("session-2");
    expect(spies.setBusy).toHaveBeenNthCalledWith(1, true);
    expect(spies.setBusy).toHaveBeenLastCalledWith(false);
  });

  it("leaves the thread when its session was deleted, directly or as a subagent", async () => {
    const { result, spies } = setup();

    await act(async () => {
      await result.current.completeWorktreeCleanup(["parent-1", "session-1"]);
    });

    expect(spies.setWorktreeCleanupTarget).toHaveBeenCalledTimes(1);
    const updater = spies.setWorktreeCleanupTarget.mock.calls[0][0] as (current: { mode: "delete" | "remove"; sessionId: string } | null) => unknown;
    expect(updater({ mode: "delete", sessionId: "parent-1" })).toBeNull();
    expect(updater({ mode: "delete", sessionId: "session-1" })).toBeNull();
    // SR-04: a newer dialog opened for an unrelated session must NOT be clobbered.
    const otherTarget = { mode: "delete" as const, sessionId: "session-other" };
    expect(updater(otherTarget)).toBe(otherTarget);
    expect(spies.closeSessionTabs).toHaveBeenCalledWith(["parent-1", "session-1"], "deleted");
    expect(spies.resetSessionRuntime).toHaveBeenCalled();
    expect(spies.setWorkspaceState).toHaveBeenCalledWith(expect.objectContaining({ workspace: "/repo" }));
  });

  it("forgets the pause points of every deleted session, and only theirs", async () => {
    setPausePoints("session-1", [{ id: "pp-1", event: "BeforeToolCall", enabled: true }]);
    setPauseNext("child-1", true);
    setPausePoints("session-2", [{ id: "pp-2", event: "BeforeDelivery", enabled: true }]);
    const { result } = setup();

    await act(async () => {
      await result.current.completeWorktreeCleanup(["session-1", "child-1"]);
    });

    expect(pausePlan("session-1")).toEqual({ points: [], pauseNext: false });
    expect(pausePlan("child-1")).toEqual({ points: [], pauseNext: false });
    expect(pausePlan("session-2").points).toHaveLength(1);
    expect(JSON.parse(localStorage.getItem("lcx-agent-debug") ?? "{}")).not.toHaveProperty("session-1");
  });

  it("keeps the runtime of a thread that is not selected when it was deleted", async () => {
    const { result, spies } = setup({ selectedSessionId: "session-2" });

    await act(async () => {
      await result.current.completeWorktreeCleanup(["session-1"]);
    });

    expect(spies.closeSessionTabs).toHaveBeenCalledWith(["session-1"], "deleted");
    expect(spies.resetSessionRuntime).not.toHaveBeenCalled();
  });

  it("stays on the thread after its worktree was removed", async () => {
    const { result, spies } = setup();

    await act(async () => {
      await result.current.completeWorktreeCleanup([]);
    });

    expect(spies.closeSessionTabs).toHaveBeenCalledWith([], "deleted");
    expect(spies.resetSessionRuntime).not.toHaveBeenCalled();
    expect(spies.setWorkspaceState).toHaveBeenCalledWith(expect.objectContaining({ workspace: "/repo" }));
  });

  it("archives the selected thread and resets thread runtime state", async () => {
    mocks.updateSessionUI.mockResolvedValue(accepted({ ...session, archived: true }));
    const { result, spies } = setup();

    await act(async () => {
      await result.current.updateSessionUI("session-1", { archived: true });
    });

    expect(spies.closeSessionTabs).toHaveBeenCalledWith(["session-1"], "archived");
    expect(spies.resetSessionRuntime).toHaveBeenCalled();
  });

  it("closes the tab of an archived thread that is not selected, without resetting the runtime", async () => {
    mocks.updateSessionUI.mockResolvedValue(accepted({ ...session, id: "session-2", archived: true }));
    const { result, spies } = setup();

    await act(async () => {
      await result.current.updateSessionUI("session-2", { archived: true });
    });

    expect(spies.closeSessionTabs).toHaveBeenCalledWith(["session-2"], "archived");
    expect(spies.resetSessionRuntime).not.toHaveBeenCalled();
  });

  it("keeps a batch out of the app's sessions when another project opens while it runs", async () => {
    // DESIGN §3.8 + useSessionsBatch: a switch mid-batch drops the notice, because the Undo belongs to
    // the project left behind. Its Core answers belong there too: the app's state now holds the new
    // project, and a session of the old one written into it would be listed and acted on as that one's.
    const { result, spies } = setup();
    mocks.updateSessionUI.mockImplementation(async (id: string) => accepted({ ...session, id, archived: true }));
    const written = () => {
      const update = spies.setWorkspaceState.mock.calls.at(-1)![0] as (state: { workspace: string; sessions: unknown[] }) => unknown;
      return update({ workspace: "/elsewhere", sessions: [] });
    };

    let answer: { done: string[]; failed: { id: string; error: string }[] } | undefined;
    await act(async () => {
      answer = await result.current.updateSessionsUI(["session-1", "session-2"], { archived: true });
    });

    // Core still has both, so the batch reports them done; the app's state keeps neither.
    expect(mocks.updateSessionUI).toHaveBeenCalledTimes(2);
    expect(answer).toEqual({ done: ["session-1", "session-2"], failed: [] });
    expect(written()).toEqual({ workspace: "/elsewhere", sessions: [] });
    // The same answers in the batch's own project do reach the app.
    expect(spies.setWorkspaceState).toHaveBeenCalledTimes(2);
  });

  it("puts a patched session older than the live window at its front, and replaces one already in it", async () => {
    const { result, spies } = setup();
    const apply = () => {
      const update = spies.setWorkspaceState.mock.calls.at(-1)![0] as (state: { sessions: unknown[] }) => { sessions: unknown[] };
      return update({ sessions: [session] }).sessions;
    };

    const older = { ...session, id: "session-9", updatedAt: "2026-09-22T04:00:00Z" };
    mocks.updateSessionUI.mockResolvedValue(accepted(older));
    await act(async () => {
      await result.current.updateSessionUI("session-9", { pinned: true });
    });
    expect(apply()).toEqual([older, session]);

    const renamed = { ...session, updatedAt: "2026-09-22T05:00:00Z" };
    mocks.updateSessionUI.mockResolvedValue(accepted(renamed));
    await act(async () => {
      await result.current.updateSessionUI("session-1", { title: "renamed" });
    });
    expect(apply()).toEqual([renamed]);
  });
});

import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Session, SessionCheckpoint, SubagentNode, SubagentTreeView } from "../../types";
import { inspectorSubject, useInspectorSubject } from "./useInspectorSubject";

const mocks = vi.hoisted(() => ({
  subagentTree: vi.fn(),
  sessionCheckpoints: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

function session(id: string): Session {
  return { id, createdAt: "2026-11-27T00:00:00Z", updatedAt: "2026-11-27T00:00:00Z", status: "completed", goal: id };
}

function child(parent: string, id: string): SubagentNode {
  return {
    sessionId: id,
    parentSessionId: parent,
    kind: "subagent",
    goal: id,
    status: "running",
    active: true,
    createdAt: "2026-11-27T00:00:00Z",
    updatedAt: "2026-11-27T00:00:00Z",
    runtime: { kind: "local", path: "/repo" },
  };
}

function checkpoint(sessionId: string, seq: number): SessionCheckpoint {
  return { sessionId, seq, at: "2026-11-27T00:00:00Z", reason: "step", json: {} };
}

const sessions = [session("a"), session("b")];
const front = { subagents: [child("b", "b-front")], subagentsIncomplete: false, checkpoints: [checkpoint("b", 1)] };

/** A promise the test settles by hand, to order Core replies against pin changes. */
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((r) => { resolve = r; });
  return { promise, resolve };
}

describe("inspectorSubject", () => {
  it("is the pinned session while it is in the session list", () => {
    expect(inspectorSubject("a", "b", sessions)).toEqual({ sessionId: "a", pinned: true });
  });

  it("follows the tab in front without a pin, or once the pinned session is gone", () => {
    expect(inspectorSubject("", "b", sessions)).toEqual({ sessionId: "b", pinned: false });
    expect(inspectorSubject("gone", "b", sessions)).toEqual({ sessionId: "b", pinned: false });
    expect(inspectorSubject("", "", sessions)).toEqual({ sessionId: "", pinned: false });
  });
});

describe("useInspectorSubject", () => {
  beforeEach(() => {
    mocks.subagentTree.mockReset();
    mocks.sessionCheckpoints.mockReset();
  });

  it("uses the front conversation's data, reading nothing, while it follows the tab in front", () => {
    const { result } = renderHook(() => useInspectorSubject({ pin: "", frontSessionId: "b", sessions, front }));
    expect(result.current).toMatchObject({ sessionId: "b", pinned: false, elsewhere: false, subagents: front.subagents, checkpoints: front.checkpoints });
    expect(mocks.subagentTree).not.toHaveBeenCalled();
  });

  it("reads a session pinned elsewhere from Core, showing none of the front's data meanwhile", async () => {
    const reply = deferred<SubagentTreeView>();
    mocks.subagentTree.mockReturnValue(reply.promise);
    mocks.sessionCheckpoints.mockResolvedValue([checkpoint("a", 7)]);
    const { result } = renderHook(() => useInspectorSubject({ pin: "a", frontSessionId: "b", sessions, front }));

    expect(result.current).toMatchObject({ sessionId: "a", pinned: true, elsewhere: true, subagents: [], checkpoints: [] });
    expect(mocks.subagentTree).toHaveBeenCalledWith("a");
    expect(mocks.sessionCheckpoints).toHaveBeenCalledWith("a", 20);

    await act(async () => reply.resolve({ nodes: [child("a", "a-1")], incomplete: true }));
    expect(result.current.subagentsIncomplete).toBe(true);
    expect(result.current.subagents.map((node) => node.sessionId)).toEqual(["a-1"]);
    expect(result.current.checkpoints.map((entry) => entry.seq)).toEqual([7]);
  });

  it("drops a reply for a session the pin has already left", async () => {
    const late = deferred<SubagentTreeView>();
    mocks.subagentTree.mockReturnValueOnce(late.promise).mockResolvedValue({ nodes: [child("c", "c-1")], incomplete: false });
    mocks.sessionCheckpoints.mockResolvedValue([]);
    const all = [...sessions, session("c")];
    const { result, rerender } = renderHook((pin: string) => useInspectorSubject({ pin, frontSessionId: "b", sessions: all, front }), { initialProps: "a" });

    rerender("c");
    await waitFor(() => expect(result.current.subagents.map((node) => node.sessionId)).toEqual(["c-1"]));
    await act(async () => late.resolve({ nodes: [child("a", "a-late")], incomplete: true }));
    expect(result.current.subagentsIncomplete).toBe(false);
    expect(result.current.sessionId).toBe("c");
    expect(result.current.subagents.map((node) => node.sessionId)).toEqual(["c-1"]);
  });

  it("reads the pinned session again after its own subagent events only", async () => {
    mocks.subagentTree.mockResolvedValue({ nodes: [], incomplete: false });
    mocks.sessionCheckpoints.mockResolvedValue([]);
    const { result } = renderHook(() => useInspectorSubject({ pin: "a", frontSessionId: "b", sessions, front }));
    await waitFor(() => expect(mocks.subagentTree).toHaveBeenCalledTimes(1));

    act(() => {
      result.current.handleRuntimeEvent({ seq: 1, at: "", type: "subagent.spawned", sessionId: "b" });
      result.current.handleRuntimeEvent({ seq: 2, at: "", type: "tool.end", sessionId: "a" });
    });
    expect(mocks.subagentTree).toHaveBeenCalledTimes(1);

    act(() => result.current.handleRuntimeEvent({ seq: 3, at: "", type: "subagent.stopped", sessionId: "a" }));
    expect(mocks.subagentTree).toHaveBeenCalledTimes(2);
  });
});

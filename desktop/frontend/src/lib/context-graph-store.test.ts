/*
 * DT07-AUDIT-F01: the shared context-graph snapshot belongs to one workspace owner, and a run-end
 * refresh asked for while an older read is on its way is made, not merged into the older answer.
 */
import { act, renderHook } from "@testing-library/react";
import { useEffect } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ContextGraphView } from "./context-evidence-types";

const bridge = vi.hoisted(() => ({ contextGraph: vi.fn() }));
vi.mock("./bridge", () => ({ bridge }));

import {
  contextGraphEntry,
  focusContextNode,
  loadContextGraph,
  resetContextGraphStore,
  setContextGraphOwner,
  useContextFocus,
  useContextGraph,
  useContextGraphOwner,
  useRefreshContextOnRunEnd,
} from "./context-graph-store";

const graph = (tag: string) => ({ revision: tag }) as unknown as ContextGraphView;
const revision = (sessionId: string) => (contextGraphEntry(sessionId).graph as unknown as { revision?: string } | undefined)?.revision;

function deferred() {
  let resolve!: (value: ContextGraphView) => void;
  const promise = new Promise<ContextGraphView>((done) => { resolve = done; });
  return { promise, resolve };
}

const settle = () => act(async () => { for (let i = 0; i < 8; i += 1) await Promise.resolve(); });

beforeEach(() => {
  bridge.contextGraph.mockReset();
  resetContextGraphStore();
});

describe("context-graph-store owner isolation", () => {
  it("drops a read of workspace A that lands after B opened, even for the same session ID", async () => {
    setContextGraphOwner("/a", 1);
    const late = deferred();
    bridge.contextGraph.mockReturnValueOnce(late.promise).mockResolvedValueOnce(graph("b"));
    const fromA = loadContextGraph("s1");

    setContextGraphOwner("/b", 2);
    expect(contextGraphEntry("s1")).toEqual({ loading: false });
    // B's own read is not joined to A's read that is still on its way.
    await act(() => loadContextGraph("s1"));
    expect(bridge.contextGraph).toHaveBeenCalledTimes(2);
    expect(revision("s1")).toBe("b");

    late.resolve(graph("a"));
    await act(() => fromA);
    expect(revision("s1")).toBe("b");
  });

  it("does not revive the first A's read after A -> B -> A, even without a new generation", async () => {
    setContextGraphOwner("/a");
    const late = deferred();
    bridge.contextGraph.mockReturnValueOnce(late.promise);
    const first = loadContextGraph("s1");
    setContextGraphOwner("/b");
    setContextGraphOwner("/a");
    late.resolve(graph("first-a"));
    await act(() => first);
    expect(contextGraphEntry("s1")).toEqual({ loading: false });
  });

  it("a late read of a previous owner takes no place among the current owner's snapshots", async () => {
    setContextGraphOwner("/a", 1);
    const late = deferred();
    bridge.contextGraph.mockReturnValueOnce(late.promise);
    const fromA = loadContextGraph("old");
    setContextGraphOwner("/b", 2);
    bridge.contextGraph.mockImplementation(async (sessionId: string) => graph(sessionId));
    const current = ["s1", "s2", "s3", "s4", "s5", "s6", "s7", "s8"];
    for (const sessionId of current) await act(() => loadContextGraph(sessionId));
    late.resolve(graph("old"));
    await act(() => fromA);
    // All eight of B's snapshots are still kept; A's answer did not push the oldest out.
    expect(current.map(revision)).toEqual(current);
  });

  it("forgets the snapshot and the focus when the same project opens again as a new generation", async () => {
    setContextGraphOwner("/a", 1);
    bridge.contextGraph.mockResolvedValueOnce(graph("gen1"));
    await act(() => loadContextGraph("s1"));
    expect(revision("s1")).toBe("gen1");
    act(() => focusContextNode("s1", "n1"));
    const focus = renderHook(() => useContextFocus());
    expect(focus.result.current).toMatchObject({ sessionId: "s1", nodeId: "n1" });

    act(() => setContextGraphOwner("/a", 2));
    expect(contextGraphEntry("s1")).toEqual({ loading: false });
    expect(focus.result.current).toBeNull();
  });

  it("invalidates cached and pending snapshots across trust changes in the same project generation", async () => {
    const late = deferred();
    bridge.contextGraph.mockResolvedValueOnce(graph("private")).mockReturnValueOnce(late.promise).mockResolvedValueOnce(graph("new"));
    const view = renderHook(({ trusted }) => {
      useContextGraphOwner("/a", 1, trusted);
      return useContextGraph("s1");
    }, { initialProps: { trusted: true } });
    await settle();
    expect(revision("s1")).toBe("private");
    act(() => { void view.result.current.load(); });
    await settle();
    view.rerender({ trusted: false });
    expect(view.result.current.graph).toBeUndefined();
    await act(() => view.result.current.load());
    expect(bridge.contextGraph).toHaveBeenCalledTimes(2);
    view.rerender({ trusted: true });
    await settle();
    late.resolve(graph("old"));
    await settle();
    expect(view.result.current.graph).toEqual(graph("new"));
  });

  it("asks the first read of a newly opened owner for that owner, never for the previous one", async () => {
    bridge.contextGraph.mockImplementation(async () => graph(`read-${bridge.contextGraph.mock.calls.length}`));
    const view = renderHook(({ workspace, generation }) => {
      useContextGraphOwner(workspace, generation);
      return useContextGraph("s1");
    }, { initialProps: { workspace: "/a", generation: 1 } });
    await settle();
    expect(bridge.contextGraph).toHaveBeenCalledTimes(1);
    expect(view.result.current.graph).toEqual(graph("read-1"));

    view.rerender({ workspace: "/b", generation: 2 });
    await settle();
    // One read for B, answered for B; nothing of A is shown meanwhile or after.
    expect(bridge.contextGraph).toHaveBeenCalledTimes(2);
    expect(view.result.current.graph).toEqual(graph("read-2"));
  });

  it("reloads an effect-driven consumer when the owner generation changes with the same session ID", async () => {
    bridge.contextGraph.mockResolvedValueOnce(graph("old")).mockResolvedValueOnce(graph("new"));
    const view = renderHook(({ generation }) => {
      useContextGraphOwner("/a", generation);
      const { graph: snapshot, load } = useContextGraph("s1", false);
      useEffect(() => { void load(); }, [load]);
      return snapshot;
    }, { initialProps: { generation: 1 } });
    await settle();
    expect(view.result.current).toEqual(graph("old"));

    view.rerender({ generation: 2 });
    await settle();
    expect(view.result.current).toEqual(graph("new"));
    expect(bridge.contextGraph).toHaveBeenCalledTimes(2);
  });
});

describe("context-graph-store run-end refresh", () => {
  it("reads once more after an older read when a run ends while it is on its way", async () => {
    setContextGraphOwner("/a", 1);
    const before = deferred();
    bridge.contextGraph.mockReturnValueOnce(before.promise).mockResolvedValueOnce(graph("after-run"));
    const { rerender } = renderHook(({ running }) => useRefreshContextOnRunEnd("s1", running), { initialProps: { running: true } });
    const pre = loadContextGraph("s1"); // the read started while the run was still going

    rerender({ running: false }); // the run ends: its refresh must not be merged into the older read
    await settle();
    expect(bridge.contextGraph).toHaveBeenCalledTimes(1); // not a second read at the same time
    before.resolve(graph("before-run"));
    await act(() => pre);
    expect(bridge.contextGraph).toHaveBeenCalledTimes(2);
    expect(revision("s1")).toBe("after-run");
    expect(contextGraphEntry("s1").loading).toBe(false);
  });

  it("makes one follow-up read for any number of changes during one read", async () => {
    setContextGraphOwner("/a", 1);
    const first = deferred();
    bridge.contextGraph.mockReturnValueOnce(first.promise).mockResolvedValueOnce(graph("second"));
    const chain = loadContextGraph("s1");
    const joined = [loadContextGraph("s1", true), loadContextGraph("s1", true), loadContextGraph("s1", true)];
    expect(joined.every((promise) => promise === chain)).toBe(true);
    first.resolve(graph("first"));
    await act(() => chain);
    expect(bridge.contextGraph).toHaveBeenCalledTimes(2);
    expect(revision("s1")).toBe("second");
  });

  it("joins a read on its way when nothing changed (a second consumer opening the session)", async () => {
    setContextGraphOwner("/a", 1);
    const first = deferred();
    bridge.contextGraph.mockReturnValueOnce(first.promise);
    const chain = loadContextGraph("s1");
    expect(loadContextGraph("s1")).toBe(chain);
    first.resolve(graph("only"));
    await act(() => chain);
    expect(bridge.contextGraph).toHaveBeenCalledTimes(1);
    expect(revision("s1")).toBe("only");
  });

  it("drops the follow-up read of a previous owner", async () => {
    setContextGraphOwner("/a", 1);
    const first = deferred();
    bridge.contextGraph.mockReturnValueOnce(first.promise);
    const chain = loadContextGraph("s1");
    void loadContextGraph("s1", true);
    setContextGraphOwner("/b", 2);
    first.resolve(graph("a"));
    await act(() => chain);
    expect(bridge.contextGraph).toHaveBeenCalledTimes(1);
    expect(contextGraphEntry("s1")).toEqual({ loading: false });
  });
});

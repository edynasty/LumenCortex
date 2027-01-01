import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HostEvent, HostEventsPage, RuntimeEvent, RuntimeEventSearchPage } from "../../types";
import { useTimelineEvents, windowEvents, WINDOW_BYTES, WINDOW_EVENTS } from "./useTimelineEvents";

const mocks = vi.hoisted(() => ({ resumeRuntimeEvents: vi.fn(), eventsHistory: vi.fn(), onRuntimeEvent: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { resumeRuntimeEvents: mocks.resumeRuntimeEvents, eventsHistory: mocks.eventsHistory }, onRuntimeEvent: mocks.onRuntimeEvent }));

function ev(cursor: number, type = "tool.end", patch: Partial<RuntimeEvent> = {}): RuntimeEvent {
  return { id: `e${cursor}`, seq: cursor, cursor, sessionId: "s1", at: "2026-11-28T10:00:00Z", type, data: {}, ...patch };
}

function page(events: HostEvent[], cursor: string, hasMore = false, prunedThrough = ""): RuntimeEventSearchPage {
  return { events, cursor, hasMore, prunedThrough, highWatermark: cursor };
}

/** A durable event as the Host delivers it: an opaque cursor, no numeric position. */
function hev(n: number, type = "tool.end", patch: Partial<HostEvent> = {}): HostEvent {
  return { id: `e${n}`, type, schemaVersion: 1, reliability: "durable", sessionId: "s1", at: "2026-11-28T10:00:00Z", cursor: `c1.${n}`, data: {}, ...patch };
}

function history(events: HostEvent[], nextCursor: string, hasMore = false, patch: Partial<HostEventsPage> = {}): HostEventsPage {
  return { events, nextCursor, hasMore, ...patch };
}

/** A live-only event (Core does not store it): it has no cursor and joins the window as it arrives. */
function liveOnly(n: number, patch: Partial<RuntimeEvent> = {}): RuntimeEvent {
  return ev(n, "edit.committed", { cursor: undefined, ...patch });
}

/** Advance the hook's flush (100 ms) and poll (1 s) intervals and settle the reads they start. */
async function elapse(ms = 0) {
  await act(async () => { await vi.advanceTimersByTimeAsync(ms); });
}

const ids = (events: RuntimeEvent[]) => events.map((event) => event.id);

let live: (event: RuntimeEvent) => void;

beforeEach(() => {
  vi.useFakeTimers();
  mocks.resumeRuntimeEvents.mockReset();
  mocks.eventsHistory.mockReset();
  mocks.onRuntimeEvent.mockReset();
  mocks.onRuntimeEvent.mockImplementation((callback: (event: RuntimeEvent) => void) => {
    live = callback;
    return () => undefined;
  });
});

afterEach(() => {
  vi.useRealTimers();
});

describe("windowEvents", () => {
  it("deduplicates live delivery and restored history by durable id", () => {
    const event = ev(42);
    expect(windowEvents([event], [{ ...event, seq: 0 }]).events).toEqual([{ ...event, seq: 0 }]);
  });

  it("keeps the newest window within the record and UTF-8 byte limits", () => {
    const rows = Array.from({ length: 600 }, (_, i) => ev(i + 1, "tool.end", { data: { content: "界".repeat(2000) } }));
    const result = windowEvents([], rows);
    expect(result.trimmed).toBe(true);
    expect(result.events.at(-1)?.id).toBe("e600");
    expect(result.events.length).toBeLessThanOrEqual(WINDOW_EVENTS);
    expect(result.events.reduce((n, row) => n + new TextEncoder().encode(JSON.stringify(row)).length, 0)).toBeLessThanOrEqual(WINDOW_BYTES);
  });
});

describe("useTimelineEvents: history through the Host", () => {
  it("reads history to the newest page before live events join, so no hole opens between them", async () => {
    let releaseSecond!: (value: HostEventsPage) => void;
    mocks.eventsHistory
      .mockResolvedValueOnce(history([hev(1), hev(2)], "c1.2", true))
      .mockReturnValueOnce(new Promise((resolve) => { releaseSecond = resolve; }))
      .mockResolvedValue(history([], "c1.4"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(mocks.eventsHistory).toHaveBeenCalledTimes(2);
    expect(mocks.eventsHistory.mock.calls[0]).toEqual(["s1", "", 1000]);
    expect(mocks.eventsHistory.mock.calls[1]).toEqual(["s1", "c1.2", 1000]);

    // A live-only event arrives while the second history page is still in flight: it waits.
    act(() => live(liveOnly(5, { at: "2026-11-28T10:00:05Z" })));
    await elapse(150);
    expect(ids(result.current.events)).not.toContain("e5");

    await act(async () => releaseSecond(history([hev(3), hev(4)], "c1.4")));
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e2", "e3", "e4", "e5"]);
    expect(result.current.loading).toBe(false);
    expect(mocks.resumeRuntimeEvents).not.toHaveBeenCalled();
  });

  it("keeps Core's history order, not the event times, and shows no Host cursor as a number", async () => {
    mocks.eventsHistory.mockResolvedValue(history([hev(1, "tool.end", { at: "2026-11-28T10:00:09Z" }), hev(2, "tool.end", { at: "2026-11-28T10:00:01Z" })], "c1.2"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e2"]);
    expect(result.current.events[0]).toMatchObject({ id: "e1", reliability: "durable" });
  });

  it("reads a durable live event from history instead of merging the notification", async () => {
    mocks.eventsHistory.mockResolvedValueOnce(history([hev(1)], "c1.1")).mockResolvedValue(history([hev(2)], "c1.2"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(result.current.events).toHaveLength(1);
    act(() => live(ev(2, "tool.end", { data: { fromLive: true } })));
    await elapse();
    expect(mocks.eventsHistory.mock.calls.at(-1)).toEqual(["s1", "c1.1", 1000]);
    expect(ids(result.current.events)).toEqual(["e1", "e2"]);
    expect(result.current.events[1].data).toEqual({});
  });

  it("does not turn local stream recovery notices into timeline rows", async () => {
    mocks.eventsHistory.mockResolvedValue(history([hev(1, "context.retrieval.completed")], "c1.1"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    act(() => {
      for (const type of ["watch.resync", "watch.refresh", "watch.closed"]) live(liveOnly(2, { type, id: undefined }));
    });
    await elapse(150);
    expect(result.current.events.map(e => e.type)).toEqual(["context.retrieval.completed"]);
  });

  it("ignores another session's events and live output", async () => {
    mocks.eventsHistory.mockResolvedValue(history([hev(1)], "c1.1"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    act(() => { live(liveOnly(7, { sessionId: "s2" })); live(ev(8, "tool.output", { cursor: undefined })); });
    await elapse(150);
    expect(ids(result.current.events)).toEqual(["e1"]);
  });

  it("rejects queued live events from a previous workspace with the same session ID", async () => {
    mocks.eventsHistory.mockResolvedValue(history([hev(1)], "c1.1"));
    const { result } = renderHook(() => useTimelineEvents("s1", "", 3));
    await elapse();
    act(() => { live(liveOnly(7, { workspaceGeneration: 1 })); live(liveOnly(8, { workspaceGeneration: 3 })); });
    await elapse(150);
    expect(ids(result.current.events)).toEqual(["e1", "e8"]);
  });

  it("leaves out Core's live relay of a sub-agent's events to its parent", async () => {
    // subagent.event is never stored (runtime durableEvent): it would be a row that disappears on reload,
    // and every child output chunk would push the root's stored events out of the window.
    mocks.eventsHistory.mockResolvedValue(history([hev(1)], "c1.1"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    act(() => { live(ev(0, "subagent.event", { id: "relay", cursor: undefined, data: { childSessionId: "c1", eventType: "tool.output" } })); });
    await elapse(150);
    expect(ids(result.current.events)).toEqual(["e1"]);
  });

  it("shows a new read while live is off: another session or a reload is not frozen as empty", async () => {
    mocks.eventsHistory.mockImplementation((sessionId: string) =>
      Promise.resolve(sessionId === "s1" ? history([hev(1)], "c1.1") : history([hev(7, "tool.end", { sessionId: "c1" })], "c1.7")));
    const { result, rerender } = renderHook(({ session }) => useTimelineEvents(session, ""), { initialProps: { session: "s1" } });
    await elapse();
    act(() => result.current.setLive(false));
    rerender({ session: "c1" });
    await elapse();
    expect(ids(result.current.events)).toEqual(["e7"]);
    expect(result.current.live).toBe(false);
    act(() => result.current.reload());
    await elapse();
    expect(ids(result.current.events)).toEqual(["e7"]);
  });

  it("reports Core's retention boundary", async () => {
    mocks.eventsHistory.mockResolvedValue(history([hev(9)], "c1.9", false, { prunedThrough: "c1.8" }));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(result.current.pruned).toBe(true);
  });

  it("keeps the window when a read fails, stops reading, and continues from its cursor on retry, never through the search", async () => {
    mocks.eventsHistory
      .mockResolvedValueOnce(history([hev(1)], "c1.1"))
      .mockRejectedValueOnce(new Error("PERMISSION_DENIED: authorization changed"))
      .mockResolvedValue(history([hev(2)], "c1.2"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse(1000);
    expect(result.current.error).toContain("PERMISSION_DENIED");
    expect(ids(result.current.events)).toEqual(["e1"]);
    const calls = mocks.eventsHistory.mock.calls.length;
    await elapse(3000);
    expect(mocks.eventsHistory.mock.calls.length).toBe(calls);
    expect(mocks.resumeRuntimeEvents).not.toHaveBeenCalled();

    act(() => result.current.retry());
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e2"]);
    expect(mocks.eventsHistory.mock.calls.at(-1)).toEqual(["s1", "c1.1", 1000]);
    expect(result.current.error).toBe("");
  });

  it("freezes what it shows while live is off and catches up when it is turned back on", async () => {
    mocks.eventsHistory.mockResolvedValue(history([hev(1)], "c1.1"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    act(() => result.current.setLive(false));
    act(() => live(liveOnly(2)));
    await elapse(150);
    expect(result.current.events).toHaveLength(1);
    act(() => result.current.setLive(true));
    expect(ids(result.current.events)).toEqual(["e1", "e2"]);
  });

  it("reads again from the start when the Host refuses the cursor", async () => {
    mocks.eventsHistory
      .mockResolvedValueOnce(history([hev(1)], "c1.1", true))
      .mockResolvedValueOnce({ events: [], hasMore: false, reset: "retention", prunedThrough: "c1.3" })
      .mockResolvedValue(history([hev(5)], "c1.5"));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e5"]);
    expect(mocks.eventsHistory.mock.calls[2]).toEqual(["s1", "", 1000]);
    expect(result.current.trimmed).toBe(true);
    expect(result.current.error).toBe("");
  });

  it("stops instead of looping when the Host refuses the start of the history", async () => {
    mocks.eventsHistory.mockResolvedValue({ events: [], hasMore: false, reset: "instance_changed" });
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse(3000);
    expect(mocks.eventsHistory).toHaveBeenCalledTimes(1);
    expect(result.current.error).toContain("instance_changed");
  });

  it("stops when a page claims more but does not advance the cursor", async () => {
    mocks.eventsHistory.mockResolvedValueOnce(history([hev(1)], "c1.1", true)).mockResolvedValue(history([], "c1.1", true));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse(3000);
    expect(mocks.eventsHistory).toHaveBeenCalledTimes(2);
    expect(result.current.error).toContain("does not advance");
  });
});

describe("useTimelineEvents: search", () => {
  it("routes a search to Core's search entry before any call and never reads Host history", async () => {
    mocks.resumeRuntimeEvents.mockResolvedValueOnce(page([hev(1)], "opaque.z", true)).mockResolvedValue(page([hev(3)], "opaque.a"));
    const { result } = renderHook(() => useTimelineEvents("s1", "bash"));
    await elapse();
    expect(mocks.resumeRuntimeEvents.mock.calls[0][0]).toMatchObject({ sessionId: "s1", search: "bash", after: "", limit: 200 });
    expect(mocks.resumeRuntimeEvents.mock.calls[1][0]).toMatchObject({ search: "bash", after: "opaque.z" });
    expect(ids(result.current.events)).toEqual(["e1", "e3"]);
    expect(mocks.eventsHistory).not.toHaveBeenCalled();
    expect(mocks.onRuntimeEvent).not.toHaveBeenCalled();
  });

  it("a failed search stays failed: it is not answered from Host history", async () => {
    mocks.resumeRuntimeEvents.mockRejectedValue(new Error("no workspace is open"));
    const { result } = renderHook(() => useTimelineEvents("s1", "bash"));
    await elapse(3000);
    expect(result.current.error).toContain("no workspace is open");
    expect(mocks.eventsHistory).not.toHaveBeenCalled();
  });

  it("reads the search again from the start when its cursor expired", async () => {
    mocks.resumeRuntimeEvents
      .mockResolvedValueOnce(page([hev(1)], "opaque.1", true))
      .mockResolvedValueOnce({ ...page([], ""), reset: "retention" })
      .mockResolvedValue(page([hev(5)], "opaque.5"));
    const { result } = renderHook(() => useTimelineEvents("s1", "bash"));
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e5"]);
    expect(mocks.resumeRuntimeEvents.mock.calls[2][0]).toMatchObject({ after: "" });
    expect(result.current.trimmed).toBe(true);
  });

  it("reports Core's retention boundary for a search", async () => {
    mocks.resumeRuntimeEvents.mockResolvedValue(page([hev(9)], "opaque.9", false, "opaque.pruned"));
    const { result } = renderHook(() => useTimelineEvents("s1", "bash"));
    await elapse();
    expect(result.current.pruned).toBe(true);
  });
});

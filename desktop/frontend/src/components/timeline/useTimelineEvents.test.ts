import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { RuntimeEvent, RuntimeEventPage } from "../../types";
import { useTimelineEvents, windowEvents, WINDOW_BYTES, WINDOW_EVENTS } from "./useTimelineEvents";

const mocks = vi.hoisted(() => ({ resumeRuntimeEvents: vi.fn(), onRuntimeEvent: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { resumeRuntimeEvents: mocks.resumeRuntimeEvents }, onRuntimeEvent: mocks.onRuntimeEvent }));

function ev(cursor: number, type = "tool.end", patch: Partial<RuntimeEvent> = {}): RuntimeEvent {
  return { id: `e${cursor}`, seq: cursor, cursor, sessionId: "s1", at: "2026-11-28T10:00:00Z", type, data: {}, ...patch };
}

function page(events: RuntimeEvent[], cursor: number, hasMore = false, prunedThrough = 0): RuntimeEventPage {
  return { events, cursor, hasMore, prunedThrough, highWatermark: cursor };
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

describe("useTimelineEvents", () => {
  it("reads history to the newest page before live events join, so no hole opens between them", async () => {
    let releaseSecond!: (value: RuntimeEventPage) => void;
    mocks.resumeRuntimeEvents
      .mockResolvedValueOnce(page([ev(1), ev(2)], 2, true))
      .mockReturnValueOnce(new Promise((resolve) => { releaseSecond = resolve; }))
      .mockResolvedValue(page([], 4));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(mocks.resumeRuntimeEvents).toHaveBeenCalledTimes(2);
    expect(mocks.resumeRuntimeEvents.mock.calls[1][0]).toMatchObject({ sessionId: "s1", after: 2 });

    // A live event arrives while the second history page is still in flight: it waits.
    act(() => live(ev(5)));
    await elapse(150);
    expect(ids(result.current.events)).not.toContain("e5");

    await act(async () => releaseSecond(page([ev(3), ev(4)], 4)));
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e2", "e3", "e4", "e5"]);
    expect(result.current.loading).toBe(false);
  });

  it("merges a live event the poll also returns once", async () => {
    mocks.resumeRuntimeEvents.mockResolvedValueOnce(page([ev(1)], 1)).mockResolvedValue(page([ev(2)], 2));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(result.current.events).toHaveLength(1);
    act(() => live(ev(2)));
    await elapse(1000);
    expect(mocks.resumeRuntimeEvents.mock.calls.length).toBeGreaterThan(1);
    expect(ids(result.current.events)).toEqual(["e1", "e2"]);
  });

  it("ignores another session's events and live output", async () => {
    mocks.resumeRuntimeEvents.mockResolvedValue(page([ev(1)], 1));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    act(() => { live(ev(7, "tool.end", { sessionId: "s2" })); live(ev(8, "tool.output")); });
    await elapse(150);
    expect(ids(result.current.events)).toEqual(["e1"]);
  });

  it("leaves out Core's live relay of a sub-agent's events to its parent", async () => {
    // subagent.event is never stored (runtime durableEvent): it would be a row that disappears on reload,
    // and every child output chunk would push the root's stored events out of the window.
    mocks.resumeRuntimeEvents.mockResolvedValue(page([ev(1)], 1));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    act(() => { live(ev(0, "subagent.event", { id: "relay", cursor: undefined, data: { childSessionId: "c1", eventType: "tool.output" } })); });
    await elapse(150);
    expect(ids(result.current.events)).toEqual(["e1"]);
  });

  it("shows a new read while live is off: another session, a search or a reload is not frozen as empty", async () => {
    mocks.resumeRuntimeEvents.mockImplementation(({ sessionId }: { sessionId: string }) =>
      Promise.resolve(page(sessionId === "s1" ? [ev(1)] : [ev(7, "tool.end", { sessionId: "c1" })], sessionId === "s1" ? 1 : 7)));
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
    mocks.resumeRuntimeEvents.mockResolvedValue(page([ev(9)], 9, false, 8));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(result.current.prunedThrough).toBe(8);
  });

  it("keeps the window when a read fails, stops reading, and continues from its cursor on retry", async () => {
    mocks.resumeRuntimeEvents
      .mockResolvedValueOnce(page([ev(1)], 1))
      .mockRejectedValueOnce(new Error("runtime closed"))
      .mockResolvedValue(page([ev(2)], 2));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse(1000);
    expect(result.current.error).toContain("runtime closed");
    expect(ids(result.current.events)).toEqual(["e1"]);
    const calls = mocks.resumeRuntimeEvents.mock.calls.length;
    await elapse(3000);
    expect(mocks.resumeRuntimeEvents.mock.calls.length).toBe(calls);

    act(() => result.current.retry());
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e2"]);
    expect(mocks.resumeRuntimeEvents.mock.calls.at(-1)?.[0]).toMatchObject({ after: 1 });
    expect(result.current.error).toBe("");
  });

  it("freezes what it shows while live is off and catches up when it is turned back on", async () => {
    mocks.resumeRuntimeEvents.mockResolvedValue(page([ev(1)], 1));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    act(() => result.current.setLive(false));
    act(() => live(ev(2)));
    await elapse(150);
    expect(result.current.events).toHaveLength(1);
    act(() => result.current.setLive(true));
    expect(ids(result.current.events)).toEqual(["e1", "e2"]);
  });

  it("reads again from the start when the history read's cursor expired", async () => {
    mocks.resumeRuntimeEvents
      .mockResolvedValueOnce(page([ev(1)], 1, true))
      .mockRejectedValueOnce(new Error("runtime event cursor expired; reload snapshot"))
      .mockResolvedValue(page([ev(5)], 5));
    const { result } = renderHook(() => useTimelineEvents("s1", ""));
    await elapse();
    expect(ids(result.current.events)).toEqual(["e1", "e5"]);
    expect(mocks.resumeRuntimeEvents.mock.calls[2][0]).toMatchObject({ after: 0 });
    expect(result.current.trimmed).toBe(true);
    expect(result.current.error).toBe("");
  });
});

import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HubEventNotice } from "../../lib/hub-types";
import type { HostEvent } from "../../types";
import { HostEventsHistoryError } from "../../lib/host-events-history-error";
import { MAX_HISTORY_TRANSIENT_RETRIES, useAgentHub } from "./useAgentHub";
import { MAX_AUTO_RECONNECT_ATTEMPTS, useHubStream, type HubReadToken } from "./useHubStream";

// Round 5 Workpack B: the Hub stream's budget is renewed only by proven application (never by a replay
// the consumer discarded), a history refusal is classified by the Host's stable code, and a failed page
// keeps its own pinned cursor while a newer live notice only advances view coverage.

const mocks = vi.hoisted(() => ({
  hubView: vi.fn(),
  startHubEvents: vi.fn(),
  stopHubEvents: vi.fn(),
  onHubEvent: vi.fn(),
  workerMessages: vi.fn(),
  controlHub: vi.fn(),
  eventsHistory: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent }));

const root = "root-r5";
let notify: (notice: HubEventNotice) => void;
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const deliver = (seq: number, notice: Partial<HubEventNotice>, stream = 1, sessionId = root) => act(() => {
  notify({ sessionId, stream, seq, events: [], ...notice });
});

function durableEvent(id: string, cursor = id, type = "session.complete"): HostEvent {
  return { id, type, sessionId: root, cursor, reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:00Z" };
}

beforeEach(() => {
  vi.resetAllMocks();
  mocks.onHubEvent.mockImplementation((fn) => { notify = fn; return () => {}; });
  mocks.hubView.mockResolvedValue({ root, agents: [{ sessionId: root, runId: "run-1", revision: 1 }], tasks: [], cursor: 1 });
  mocks.startHubEvents.mockResolvedValue(1);
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.controlHub.mockResolvedValue({ status: "accepted", verb: "steer" });
  mocks.eventsHistory.mockResolvedValue({ events: [], nextCursor: "", hasMore: false });
});

afterEach(() => {
  vi.useRealTimers();
});

describe("R5-B1 — a discarded replay never renews the reconnect budget", () => {
  it("consumes the budget to exhaustion while every restart resumes the applied cursor", async () => {
    vi.useFakeTimers();
    const replayed = durableEvent("applied-once", "c2");
    let starts = 0;
    mocks.startHubEvents.mockImplementation(async () => {
      const id = ++starts;
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 1, events: [], opened: true, cursor: "c1" }), 5);
      // Every stream replays the same durable event; only the first delivery is new to the consumer.
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 2, events: [replayed], cursor: "c2" }), 180);
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 3, events: [], closed: true, end: "failed", error: "dropped" }), 190);
      return id;
    });

    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(10);
    await tick(155);
    await tick(400_000);

    // The first stream's event was new (credited); every replay after it was discarded, so the five
    // remaining closes exhaust the budget and no further stream is started.
    expect(starts).toBe(MAX_AUTO_RECONNECT_ATTEMPTS + 1);
    expect(result.current.streamExhausted).toBe(true);
    // The stream closed before a view read could cover the later delivery; retry from c1.
    expect(mocks.startHubEvents.mock.calls.slice(1).every(([, after]) => after === "c1")).toBe(true);
    expect(result.current.eventsLost).toBe(false);
  });

  it("renews the budget for an event the consumer newly applied", async () => {
    vi.useFakeTimers();
    let starts = 0;
    mocks.startHubEvents.mockImplementation(async () => {
      const id = ++starts;
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 1, events: [], opened: true, cursor: "c1" }), 5);
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 2, events: [durableEvent(`fresh-${id}`, `c${id + 1}`)], cursor: `c${id + 1}` }), 15);
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 3, events: [], closed: true, end: "failed" }), 25);
      return id;
    });

    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(200_000);

    // Each stream applied a new event, so the budget never runs out.
    expect(starts).toBeGreaterThan(MAX_AUTO_RECONNECT_ATTEMPTS);
    expect(result.current.streamExhausted).toBe(false);
  });
});

describe("R5-B2/B3 — the stable Host code classifies a failed history read", () => {
  it("retries a transient refusal from the same cursor and fails closed on a terminal one", async () => {
    vi.useFakeTimers();
    mocks.eventsHistory.mockRejectedValueOnce(new HostEventsHistoryError({ code: "UNAVAILABLE", retry: "after_reconcile", message: "recovering after a permission denied response from storage" }));
    const transient = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(36_000);
    expect(mocks.eventsHistory.mock.calls.map(([, after]) => after)).toEqual(["c1", "c1"]);
    expect(transient.result.current.eventsLost).toBe(false);
    transient.unmount();

    mocks.eventsHistory.mockReset();
    mocks.eventsHistory.mockRejectedValue(new HostEventsHistoryError({ code: "NOT_SUPPORTED", retry: "never", message: "temporarily offline" }));
    const terminal = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(90_000);
    expect({ reads: mocks.eventsHistory.mock.calls.length, lost: terminal.result.current.eventsLost }).toEqual({ reads: 1, lost: true });
  });
});

describe("R5-B4 — a failed page keeps its pinned cursor", () => {
  it("retries the failed page before a newer live notice's cursor, then continues the chain", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(200);

    for (let i = 2; i <= 6; i++) mocks.eventsHistory.mockResolvedValueOnce({ events: [], nextCursor: `c${i}`, hasMore: true });
    mocks.eventsHistory.mockRejectedValueOnce(new Error("temporarily offline"));
    await tick(31_100);
    expect(mocks.eventsHistory).toHaveBeenLastCalledWith(root, "c6", 200);
    expect(result.current.error).toContain("temporarily offline");

    // A live notice advances view coverage to c20; the reader still owes page c6.
    deliver(2, { events: [durableEvent("newer-event", "c20", "session.complete")], cursor: "c20" });
    await tick(4_000);
    expect(mocks.eventsHistory.mock.calls.map(([, after]) => after)).toEqual(["c1", "c2", "c3", "c4", "c5", "c6", "c6"]);

    // The pinned page completes and the chain continues from its own next cursor.
    mocks.eventsHistory.mockResolvedValueOnce({ events: [], nextCursor: "c7", hasMore: true });
    await tick(32_000);
    expect(mocks.eventsHistory.mock.calls.at(-1)?.[1]).toBe("c7");
    expect(result.current.error).toBe("");
  });

  it("bounds automatic transient retries of the pinned page and resumes it on manual refresh", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(200);
    mocks.eventsHistory.mockRejectedValue(new Error("upstream history 503"));
    await tick(300_000);
    const pinned = mocks.eventsHistory.mock.calls.filter(([, after]) => after === "c1").length;
    expect(pinned).toBe(MAX_HISTORY_TRANSIENT_RETRIES + 1);

    mocks.eventsHistory.mockResolvedValue({ events: [], nextCursor: "c2", hasMore: false });
    await act(async () => { result.current.refresh(); });
    await tick(0);
    expect(mocks.eventsHistory.mock.calls.at(-1)?.[1]).toBe("c1");
    expect(result.current.error).toBe("");
  });
});

describe("R5-B3 — stream token and remount safety", () => {
  it("advances event progress only for a page completed without a newer notice", async () => {
    const handlers = { onNotice: vi.fn(), onMissed: vi.fn(), onLost: vi.fn(), onEnd: vi.fn(), onError: vi.fn() };
    const starts: Array<{ resolve: (id: number) => void }> = [];
    mocks.startHubEvents.mockImplementation(() => {
      const { promise, resolve } = Promise.withResolvers<number>();
      starts.push({ resolve });
      return promise;
    });
    let listener: (notice: HubEventNotice) => void = () => {};
    mocks.onHubEvent.mockImplementation((fn) => { listener = fn; return () => {}; });
    const say = (notice: Partial<HubEventNotice> & { stream: number; seq: number }) => act(() => {
      listener({ sessionId: root, events: [], ...notice });
    });

    const hook = renderHook(() => useHubStream(root, "off", handlers));
    act(() => hook.result.current.viewRead());
    await act(async () => { starts[0].resolve(1); });
    say({ stream: 1, seq: 1, opened: true, cursor: "c1" });

    const token: HubReadToken = hook.result.current.beginRead();
    expect(token).toMatchObject({ session: root, cursor: "c1" });
    // The view read this token belongs to covered c1 and promotes it.
    act(() => hook.result.current.viewRead(token));
    expect(hook.result.current.beginRead().cursor).toBe("c1");
    // A page that continues from where the chain left the applied position advances event progress.
    act(() => hook.result.current.advanceReconciledCursor(token, "c7", "c1"));
    expect(hook.result.current.beginRead().cursor).toBe("c7");
    // A page that no longer continues from it cannot move the applied position backwards.
    act(() => hook.result.current.advanceReconciledCursor(token, "c9", "c1"));
    expect(hook.result.current.beginRead().cursor).toBe("c7");
    // A later live notice only advances view coverage, never event progress on its own.
    say({ stream: 1, seq: 2, cursor: "c20", events: [{ id: "e20", type: "tool.end", schemaVersion: 1, reliability: "durable", at: "2026-12-03T00:00:00Z", cursor: "c20" }] });
    expect(hook.result.current.beginRead().cursor).toBe("c20");
    // A page that was read before that notice cannot drag the applied position back to its own cursor.
    const stale: HubReadToken = { ...hook.result.current.beginRead(), cursor: "c7", appliedAt: 0 };
    act(() => hook.result.current.advanceReconciledCursor(stale, "c8", "c7"));
    expect(hook.result.current.beginRead().cursor).toBe("c20");
  });

  it("never stops the stream a newer mount owns", async () => {
    mocks.startHubEvents.mockResolvedValue(7);
    mocks.onHubEvent.mockImplementation(() => () => {});
    const handlers = () => ({ onNotice: vi.fn(), onMissed: vi.fn(), onLost: vi.fn(), onEnd: vi.fn(), onError: vi.fn() });
    const older = renderHook(() => useHubStream(root, "off", handlers()));
    const newer = renderHook(() => useHubStream(root, "off", handlers()));
    act(() => newer.result.current.viewRead());
    await act(async () => { await Promise.resolve(); });
    older.unmount();
    expect(mocks.stopHubEvents).not.toHaveBeenCalled();
    newer.unmount();
    expect(mocks.stopHubEvents).toHaveBeenCalledTimes(1);
  });

  it("starts a remount fresh and ignores a previous mount's notices and cursor", async () => {
    const starts: Array<{ resolve: (id: number) => void }> = [];
    mocks.startHubEvents.mockImplementation(() => {
      const { promise, resolve } = Promise.withResolvers<number>();
      starts.push({ resolve });
      return promise;
    });
    let listeners: Array<(notice: HubEventNotice) => void> = [];
    mocks.onHubEvent.mockImplementation((fn) => {
      listeners.push(fn);
      return () => { listeners = listeners.filter((entry) => entry !== fn); };
    });
    const say = (notice: Partial<HubEventNotice> & { stream: number; seq: number }) => act(() => {
      for (const listener of [...listeners]) listener({ sessionId: root, events: [], ...notice });
    });
    const handlers = () => ({ onNotice: vi.fn(), onMissed: vi.fn(), onLost: vi.fn(), onEnd: vi.fn(), onError: vi.fn() });

    const first = renderHook(() => useHubStream(root, "off", handlers()));
    act(() => first.result.current.viewRead());
    await act(async () => { starts[0].resolve(1); });
    say({ stream: 1, seq: 1, opened: true, cursor: "c1" });
    act(() => first.result.current.viewRead(first.result.current.beginRead()));
    expect(first.result.current.beginRead().cursor).toBe("c1");
    first.unmount();

    // The remount takes no position of the previous mount and holds bounded notices until its start
    // answers; the stale stream's notices are dropped, never applied.
    const secondHandlers = handlers();
    const second = renderHook(() => useHubStream(root, "off", secondHandlers));
    expect(second.result.current.beginRead()).toMatchObject({ session: root, cursor: "" });
    for (let seq = 2; seq < 100; seq++) say({ stream: 1, seq, cursor: `c${seq}`, events: [] });
    act(() => second.result.current.viewRead());
    await act(async () => { starts[1].resolve(2); });
    expect(secondHandlers.onNotice).not.toHaveBeenCalled();
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith(root, "");
    say({ stream: 2, seq: 1, opened: true, cursor: "c30" });
    expect(secondHandlers.onNotice).toHaveBeenCalledTimes(1);
    expect(second.result.current.beginRead().cursor).toBe("c30");
  });
});

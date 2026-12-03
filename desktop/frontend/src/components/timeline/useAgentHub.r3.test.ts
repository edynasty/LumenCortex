import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentHub } from "./useAgentHub";
import { MAX_AUTO_RECONNECT_ATTEMPTS } from "./useHubStream";
import { HostEventsHistoryError } from "../../lib/host-events-history-error";
import { copy } from "../../lib/i18n/app-copy";
import type { HubEventNotice, WorkerMessage } from "../../lib/hub-types";
import type { HostEvent } from "../../types";

const mocks = vi.hoisted(() => ({
  hubView: vi.fn(),
  startHubEvents: vi.fn(),
  stopHubEvents: vi.fn(),
  onHubEvent: vi.fn(),
  workerMessages: vi.fn(),
  controlHub: vi.fn(),
  eventsHistory: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
  onHubEvent: mocks.onHubEvent,
}));

const root = "root-r3";
let notify: (notice: HubEventNotice) => void;
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const deliver = (seq: number, notice: Partial<HubEventNotice>, stream = 1, sessionId = root) => act(() => {
  notify({ sessionId, stream, seq, events: [], ...notice });
});

function durableSteerApplied(id: string, cursor: string, sessionId = root): HostEvent {
  return {
    id,
    type: "agent.steer.applied",
    sessionId,
    cursor,
    reliability: "durable",
    schemaVersion: 1,
    at: "2026-12-03T00:00:00Z",
    data: { requestSeq: 1, steerSeq: 1 },
  };
}

beforeEach(() => {
  vi.resetAllMocks();
  mocks.onHubEvent.mockImplementation((fn) => { notify = fn; return () => {}; });
  mocks.hubView.mockResolvedValue({ root, agents: [{ sessionId: root, runId: "run-1", revision: 1 }], tasks: [], cursor: 1 });
  mocks.startHubEvents.mockResolvedValue(1);
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.controlHub.mockResolvedValue({ status: "accepted", verb: "steer", note: "queued" });
  mocks.eventsHistory.mockResolvedValue({ events: [], nextCursor: "", hasMore: false });
});

afterEach(() => {
  vi.useRealTimers();
});

describe("R3 Workpack B — Bounded Reconnect, Idempotency, Fail-Closed History, Pagination, and WorkerMessage ACK", () => {
  // R2-SOL-02 / B1: finite automatic retry budget, exhausted state, polling does not bypass budget,
  // explicit manual reconnect resets budget and recovers, unmount stops all timers.
  it("stops automatic subscribe retries after budget exhaustion while preserving view, and allows explicit reconnect", async () => {
    vi.useFakeTimers();
    mocks.startHubEvents.mockRejectedValue(new Error("stream transport unavailable"));

    const { result, unmount } = renderHook(() => useAgentHub(root, copy.en));
    await tick(0);
    await tick(600_000);
    const at10m = mocks.startHubEvents.mock.calls.length;
    await tick(600_000);
    const at20m = mocks.startHubEvents.mock.calls.length;

    expect(at10m).toBe(MAX_AUTO_RECONNECT_ATTEMPTS);
    expect(at20m).toBe(at10m);
    expect(result.current.view?.root).toBe(root);
    expect(result.current.streamExhausted).toBe(true);
    expect(result.current.streamEnd).toBe(copy.en.hubStreamDegraded);

    // Explicit manual recovery resets budget and connects when transport returns.
    mocks.startHubEvents.mockResolvedValueOnce(9);
    await act(async () => {
      result.current.reconnectStream();
    });
    await tick(0);
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(at20m + 1);
    expect(result.current.streamLive).toBe(true);
    expect(result.current.streamExhausted).toBe(false);

    unmount();
    await tick(60_000);
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(at20m + 1);
  });

  // B1: a healthy open resets the failure counter, and switching rootSessionId resets exhausted budget.
  it("resets retry budget after healthy open and on rootSessionId switch", async () => {
    vi.useFakeTimers();
    mocks.startHubEvents
      .mockRejectedValueOnce(new Error("transient-1"))
      .mockRejectedValueOnce(new Error("transient-2"))
      .mockResolvedValueOnce(3);

    const { result, rerender } = renderHook(({ id }) => useAgentHub(id, copy.en), { initialProps: { id: root } });
    await tick(0); // fail 1 -> retry at 1s
    await tick(3_000); // fail 2 -> retry at 5s
    await tick(3_000); // t=6s -> attempt 3 succeeds!
    expect(result.current.streamLive).toBe(true);
    expect(result.current.streamExhausted).toBe(false);
    deliver(1, { opened: true, cursor: "c1" }, 3);
    // R3-SOL-01: Opened alone does not reset retry budget; proven useful event progress does.
    deliver(2, { cursor: "c2", events: [{ id: "ev-ok", type: "run.started", sessionId: root, cursor: "c2", reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:00Z" }] }, 3);

    // Now transport permanently fails; full fresh budget of MAX_AUTO_RECONNECT_ATTEMPTS applies after close.
    mocks.startHubEvents.mockRejectedValue(new Error("permanent"));
    const callsBeforeClose = mocks.startHubEvents.mock.calls.length;
    deliver(3, { closed: true, end: "failed", error: "dropped" }, 3);
    await tick(600_000);
    expect(mocks.startHubEvents.mock.calls.length - callsBeforeClose).toBe(MAX_AUTO_RECONNECT_ATTEMPTS);
    expect(result.current.streamExhausted).toBe(true);

    // Switching root session starts with a fresh retry budget.
    mocks.startHubEvents.mockResolvedValueOnce(11);
    mocks.hubView.mockResolvedValue({ root: "root-b", agents: [{ sessionId: "root-b", runId: "run-b", revision: 1 }], tasks: [], cursor: 1 });
    rerender({ id: "root-b" });
    await tick(0);
    expect(result.current.streamLive).toBe(true);
    expect(result.current.streamExhausted).toBe(false);
  });

  // R2-SOL-03 / B2: identical durable event replayed across History <-> Live, duplicate Live,
  // gap/reconnect replay, and post-reset replay must NEVER mutate a newer steer.
  it("deduplicates identical durable steer.applied across History -> Live, Live -> History, duplicate Live, and post-reset replay", async () => {
    vi.useFakeTimers();
    const ev1 = durableSteerApplied("ev-applied-1", "c2");
    const ev2 = durableSteerApplied("ev-applied-2", "c3");

    const { result, rerender } = renderHook(({ id }) => useAgentHub(id, copy.en), { initialProps: { id: root } });
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(150);

    // History -> Live
    await act(async () => { await result.current.steer(root, "first steer"); });
    mocks.eventsHistory.mockResolvedValueOnce({ events: [ev1], nextCursor: "c2", hasMore: false });
    await tick(30_000);
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown"]);

    await act(async () => { await result.current.steer(root, "second steer"); });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "queued"]);

    // Same durable event arrives late on Live -> MUST NOT affect second steer!
    deliver(2, { cursor: "c2", events: [ev1] });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "queued"]);

    // Live -> History + duplicate Live
    deliver(3, { cursor: "c3", events: [ev2] });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "unknown"]);
    await act(async () => { await result.current.steer(root, "third steer"); });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "unknown", "queued"]);

    // Duplicate Live delivery of ev2 -> MUST NOT affect third steer!
    deliver(4, { cursor: "c3", events: [ev2] });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "unknown", "queued"]);

    // Same ev2 arrives via History catch-up -> MUST NOT affect third steer!
    mocks.eventsHistory.mockResolvedValueOnce({ events: [ev2], nextCursor: "c3", hasMore: false });
    await tick(30_000);
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "unknown", "queued"]);

    // Stream reset (onLost) marks existing queued steers unknown; a new steer sent AFTER reset
    // must NOT be flipped by a post-reset replay of ev2!
    mocks.startHubEvents.mockResolvedValueOnce(2);
    deliver(5, { closed: true, end: "resync", reset: true, cursor: "c9" });
    await tick(3_000); // reconnects as stream 2
    deliver(1, { opened: true, cursor: "c10" }, 2);
    await tick(150);
    await act(async () => { await result.current.steer(root, "fourth steer after reset"); });
    expect(result.current.steers[result.current.steers.length - 1]?.status).toBe("queued");

    deliver(2, { cursor: "c10", events: [ev2] }, 2);
    expect(result.current.steers[result.current.steers.length - 1]?.status).toBe("queued");

    // Switching rootSessionId clears dedup state cleanly for the new session.
    mocks.hubView.mockResolvedValue({ root: "other-root", agents: [{ sessionId: "other-root", runId: "run-2", revision: 1 }], tasks: [], cursor: 1 });
    mocks.startHubEvents.mockResolvedValueOnce(3);
    rerender({ id: "other-root" });
    await tick(0);
    expect(result.current.steers).toEqual([]);
  });

  // B3: frontend fails closed when eventsHistory refuses a page (e.g. unknown required event)
  // without advancing cursor, surfacing streamError and marking queued steers unknown.
  it("fails closed without advancing cursor when eventsHistory rejects an unsupported event page", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useAgentHub(root, copy.en));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(150);

    await act(async () => { await result.current.steer(root, "pending steer"); });
    expect(result.current.steers.map((s) => s.status)).toEqual(["queued"]);

    mocks.eventsHistory.mockRejectedValueOnce(new HostEventsHistoryError({ code: "NOT_SUPPORTED", retry: "never", message: "future.required" }));
    await tick(30_000);

    expect(result.current.eventsLost).toBe(true);
    expect(result.current.error).toContain("future.required");
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown"]);
    // Next reconcile must not advance past the refused page (cursor was dropped to "").
    const callsAfterRefusal = mocks.eventsHistory.mock.calls.length;
    await tick(30_000);
    expect(mocks.eventsHistory.mock.calls.length).toBe(callsAfterRefusal);
  });

  // B4: > 5 pages of durable history keeps page 5's cursor (does NOT wipe cursor / fire onLost)
  // and continues reading pages 6..7 on the next bounded tick even with zero new Live notices.
  it("preserves cursor past the 5-page batch cap and continues reading remaining history pages", async () => {
    vi.useFakeTimers();
    const pages: Record<string, { events: HostEvent[]; nextCursor: string; hasMore: boolean }> = {
      c1: { events: [{ id: "h1", type: "run.started", sessionId: root, cursor: "c2", reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:01Z" }], nextCursor: "c2", hasMore: true },
      c2: { events: [{ id: "h2", type: "run.started", sessionId: root, cursor: "c3", reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:02Z" }], nextCursor: "c3", hasMore: true },
      c3: { events: [{ id: "h3", type: "run.started", sessionId: root, cursor: "c4", reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:03Z" }], nextCursor: "c4", hasMore: true },
      c4: { events: [{ id: "h4", type: "run.started", sessionId: root, cursor: "c5", reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:04Z" }], nextCursor: "c5", hasMore: true },
      c5: { events: [{ id: "h5", type: "run.started", sessionId: root, cursor: "c6", reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:05Z" }], nextCursor: "c6", hasMore: true },
      c6: { events: [{ id: "h6", type: "run.started", sessionId: root, cursor: "c7", reliability: "durable", schemaVersion: 1, at: "2026-12-03T00:00:06Z" }], nextCursor: "c7", hasMore: true },
      c7: { events: [durableSteerApplied("h7-applied", "c8")], nextCursor: "c8", hasMore: false },
    };
    const seenAfters: string[] = [];
    mocks.eventsHistory.mockImplementation(async (_id: string, after: string) => {
      seenAfters.push(after);
      return pages[after] ?? { events: [], nextCursor: "", hasMore: false };
    });

    const { result } = renderHook(() => useAgentHub(root, copy.en));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(150);

    await act(async () => { await result.current.steer(root, "waiting for page 7"); });

    // First 30s reconcile tick reads pages 1..5 (c1..c5 -> advances cursor to c6, does NOT reset!).
    await tick(30_000);
    expect(seenAfters).toEqual(["c1", "c2", "c3", "c4", "c5"]);
    expect(result.current.eventsLost).toBe(false);

    // Next bounded continuation tick (with ZERO new Live notices!) continues from c6 -> reads c6 and c7!
    await tick(3_000);
    expect(seenAfters).toEqual(["c1", "c2", "c3", "c4", "c5", "c6", "c7"]);
    expect(result.current.eventsLost).toBe(false);
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown"]);
  });

  // B5: WorkerMessage delivery updates in place on Core without changing seq (queued -> delivered -> acked).
  // Desktop must refresh unacked messages using Core's existing GetWorkerMessages(after=oldestUnacked-1)
  // and update their delivery state in place, then resume incremental polling once all are acked.
  it("refreshes unacked WorkerMessage delivery state (queued -> delivered -> acked) without changing seq", async () => {
    vi.useFakeTimers();
    const msg1: WorkerMessage = {
      seq: 1,
      id: "wm-1",
      rootId: root,
      senderId: root,
      recipientId: "worker-a",
      body: "already acked",
      delivery: "acked",
      ackedAt: "2026-12-03T00:00:01Z",
      attempts: 1,
      createdAt: "2026-12-03T00:00:00Z",
    };
    const msg2Base: WorkerMessage = {
      seq: 2,
      id: "wm-2",
      rootId: root,
      senderId: root,
      recipientId: "worker-a",
      body: "check tests",
      delivery: "queued",
      attempts: 0,
      createdAt: "2026-12-03T00:00:02Z",
    };
    let delivery2: WorkerMessage["delivery"] = "queued";
    const queriedAfters: number[] = [];
    mocks.workerMessages.mockImplementation(async (_root: string, after: number) => {
      queriedAfters.push(after);
      const rows: WorkerMessage[] = [];
      if (after < 1) rows.push(msg1);
      if (after < 2) {
        rows.push({
          ...msg2Base,
          delivery: delivery2,
          ackedAt: delivery2 === "acked" ? "2026-12-03T00:00:05Z" : undefined,
        });
      }
      return { messages: rows, cursor: 2, hasMore: false };
    });

    const { result } = renderHook(() => useAgentHub(root, copy.en));
    await tick(0);
    expect(result.current.messages.map((m) => [m.seq, m.delivery])).toEqual([[1, "acked"], [2, "queued"]]);

    // Because seq 1 is already acked and seq 2 is queued, next poll queries from after=1 (not 0!).
    queriedAfters.length = 0;
    delivery2 = "delivered";
    await tick(2_000);
    expect(queriedAfters).toEqual([1]);
    expect(result.current.messages.map((m) => [m.seq, m.delivery])).toEqual([[1, "acked"], [2, "delivered"]]);

    // Core marks seq=2 acked (seq unchanged) -> next poll queries after=1 and updates seq=2 to acked!
    queriedAfters.length = 0;
    delivery2 = "acked";
    await tick(2_000);
    expect(queriedAfters).toEqual([1]);
    expect(result.current.messages.map((m) => [m.seq, m.delivery])).toEqual([[1, "acked"], [2, "acked"]]);
    expect(result.current.messages[1].ackedAt).toBe("2026-12-03T00:00:05Z");

    // Once all messages are acked, subsequent polls resume incremental cursor (after=2)!
    queriedAfters.length = 0;
    await tick(2_000);
    expect(queriedAfters).toEqual([2]);
  });
});

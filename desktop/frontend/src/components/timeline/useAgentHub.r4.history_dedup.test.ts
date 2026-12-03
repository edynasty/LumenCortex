import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentHub, MAX_HISTORY_TRANSIENT_RETRIES, MAX_SEEN_STEER_EVENTS } from "./useAgentHub";
import { HostEventsHistoryError } from "../../lib/host-events-history-error";
import { copy } from "../../lib/i18n/app-copy";
import type { HubEventNotice } from "../../lib/hub-types";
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

const root = "root-r4-cd";
let notify: (notice: HubEventNotice) => void;
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const deliver = (seq: number, notice: Partial<HubEventNotice>, stream = 1, sessionId = root) => act(() => {
  notify({ sessionId, stream, seq, events: [], ...notice });
});

function durableEvent(id: string, type = "session.complete", cursor = id, sessionId = root): HostEvent {
  return {
    id,
    type,
    sessionId,
    cursor,
    reliability: "durable",
    schemaVersion: 1,
    at: "2026-12-03T00:00:00Z",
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

describe("R4 Workpack C (R3-SOL-04) — History cursor preservation & transient vs terminal error recovery", () => {
  it("retries page 6 from preserved cursor c6 after transient error with zero new Live notices and clears error on recovery", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(150);

    for (let i = 1; i <= 5; i++) {
      mocks.eventsHistory.mockResolvedValueOnce({
        events: [durableEvent(`h${i}`, "run.started", `c${i + 1}`)],
        nextCursor: `c${i + 1}`,
        hasMore: true,
      });
    }
    mocks.eventsHistory.mockRejectedValueOnce(new Error("temporary history read failure"));
    mocks.eventsHistory.mockResolvedValueOnce({
      events: [durableEvent("h6", "run.started", "c7")],
      nextCursor: "c7",
      hasMore: true,
    });
    mocks.eventsHistory.mockResolvedValueOnce({
      events: [durableEvent("h7", "agent.steer.applied", "c8")],
      nextCursor: "c8",
      hasMore: false,
    });

    await act(async () => { await result.current.steer(root, "waiting for c8"); });
    expect(result.current.steers.map((s) => s.status)).toEqual(["queued"]);

    // t=30s reads c1..c5; t=31s reads c6 and hits transient failure -> must NOT reset cursor or fire eventsLost!
    await tick(31_100);
    expect(mocks.eventsHistory.mock.calls.map((args) => args[1])).toEqual(["c1", "c2", "c3", "c4", "c5", "c6"]);
    expect(result.current.eventsLost).toBe(false);
    expect(result.current.error).toContain("temporary history read failure");
    expect(result.current.steers.map((s) => s.status)).toEqual(["queued"]);

    // With ZERO new Live notices, bounded backoff retries c6 -> recovers c6 and c7 (c8), clears transient error!
    await tick(10_000);
    expect(mocks.eventsHistory.mock.calls.map((args) => args[1])).toEqual(["c1", "c2", "c3", "c4", "c5", "c6", "c6", "c7"]);
    expect(result.current.eventsLost).toBe(false);
    expect(result.current.error).toBe("");
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown"]);
  });

  it("bounds transient history retries, preserves cursor without skipping, and allows manual refresh recovery", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });
    await tick(150);

    for (let i = 1; i <= 5; i++) {
      mocks.eventsHistory.mockResolvedValueOnce({ events: [], nextCursor: `c${i + 1}`, hasMore: true });
    }
    mocks.eventsHistory.mockRejectedValue(new Error("upstream history 503"));

    // First 30s reconcile reads c1..c5, then c6 hits initial fail + MAX_HISTORY_TRANSIENT_RETRIES retries and stops!
    await tick(300_000);
    const c6CallsAt5m = mocks.eventsHistory.mock.calls.filter((args) => args[1] === "c6").length;
    await tick(300_000);
    const c6CallsAt10m = mocks.eventsHistory.mock.calls.filter((args) => args[1] === "c6").length;

    expect(c6CallsAt5m).toBe(MAX_HISTORY_TRANSIENT_RETRIES + 1);
    expect(c6CallsAt10m).toBe(c6CallsAt5m);
    expect(result.current.eventsLost).toBe(false);
    expect(result.current.error).toContain("upstream history 503");

    // Manual refresh resumes from preserved c6 (never skipped!) and recovers when backend returns.
    mocks.eventsHistory.mockResolvedValueOnce({
      events: [durableEvent("h6-rec", "run.started", "c7")],
      nextCursor: "c7",
      hasMore: false,
    });
    await act(async () => { result.current.refresh(); });
    await tick(0);
    const c6CallsAfterManual = mocks.eventsHistory.mock.calls.filter((args) => args[1] === "c6").length;
    expect(c6CallsAfterManual).toBe(c6CallsAt10m + 1);
    expect(result.current.error).toBe("");
  });

  it("still fails closed on terminal history contract refusals (schema/type/cursor/permission) without retrying or skipping", async () => {
    vi.useFakeTimers();
    const terminalErrors = [
      ["NOT_SUPPORTED", "event type unsupported by this Desktop: future.required"],
      ["SCHEMA_TOO_NEW", "event schema newer than this Desktop supports: schema 2"],
      ["SCHEMA_TOO_NEW", "event cursor schema newer than this Desktop supports: cursor schema 9"],
      ["PERMISSION_DENIED", "session forbidden"],
    ];
    for (const [code, msg] of terminalErrors) {
      mocks.eventsHistory.mockReset();
      mocks.eventsHistory.mockRejectedValueOnce(new HostEventsHistoryError({ code, retry: "never", message: msg }));
      const { result, unmount } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
      await tick(0);
      deliver(1, { opened: true, cursor: "c1" });
      await tick(150);

      await tick(30_000);
      expect(result.current.eventsLost).toBe(true);
      expect(result.current.error).toContain(msg);
      const callsAfterRefusal = mocks.eventsHistory.mock.calls.length;
      await tick(120_000);
      expect(mocks.eventsHistory.mock.calls.length).toBe(callsAfterRefusal);
      unmount();
    }
  });
});

describe("R4 Workpack D (R3-SOL-05) — Bounded steer dedup isolation under >4096 durable & steer event pressure", () => {
  it("isolates steer dedup from >4096 non-steer durable filler events so replayed old agent.steer.applied never mutates fresh steer", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    const oldApplied = durableEvent("old-applied", "agent.steer.applied", "c-old");
    deliver(1, { opened: true, cursor: "c1" });
    await act(async () => { await result.current.steer(root, "first"); });
    deliver(2, { cursor: oldApplied.cursor, events: [oldApplied] });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown"]);

    // Flood 5000 non-steer durable events (> MAX_SEEN_DURABLE_EVENTS).
    for (let page = 0; page < 25; page++) {
      const batch = Array.from({ length: 200 }, (_, idx) => durableEvent(`filler-${page}-${idx}`, "session.complete"));
      deliver(page + 3, { cursor: batch.at(-1)?.cursor, events: batch });
    }

    await act(async () => { await result.current.steer(root, "fresh"); });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "queued"]);
    expect(result.current.eventsLost).toBe(false);

    // Replay old-applied across Live and History -> fresh steer MUST stay queued!
    deliver(30, { cursor: oldApplied.cursor, events: [oldApplied] });
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "queued"]);

    mocks.eventsHistory.mockResolvedValueOnce({ events: [oldApplied], nextCursor: "c-old", hasMore: false });
    await tick(30_000);
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown", "queued"]);
  });

  it("handles >4096 distinct unidentified agent.steer.applied events with bounded memory and no silent FIFO eviction", async () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useAgentHub(root, copy.en, "/ws-a", 1));
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" });

    // Deliver exactly MAX_SEEN_STEER_EVENTS (4096) distinct unidentified steer.applied events (not yet saturated).
    const firstSteerEvent = durableEvent("steer-0", "agent.steer.applied", "cs-0");
    let seq = 2;
    for (let offset = 0; offset < MAX_SEEN_STEER_EVENTS; offset += 256) {
      const count = Math.min(256, MAX_SEEN_STEER_EVENTS - offset);
      const batch = Array.from({ length: count }, (_, idx) => {
        const n = offset + idx;
        return n === 0 ? firstSteerEvent : durableEvent(`steer-${n}`, "agent.steer.applied", `cs-${n}`);
      });
      deliver(seq++, { cursor: batch.at(-1)?.cursor, events: batch });
    }

    await act(async () => { await result.current.steer(root, "at-capacity-fresh"); });
    expect(result.current.steers.at(-1)?.status).toBe("queued");
    expect(result.current.eventsLost).toBe(false);

    // Replay steer-0 at full capacity -> still deduplicated, fresh steer stays queued!
    deliver(seq++, { cursor: firstSteerEvent.cursor, events: [firstSteerEvent] });
    expect(result.current.steers.at(-1)?.status).toBe("queued");

    // Push past MAX_SEEN_STEER_EVENTS (4097th distinct steer.applied) -> must fail safe (eventsLost = true, bounded, no silent eviction).
    deliver(seq++, { cursor: "cs-overflow", events: [durableEvent("steer-overflow", "agent.steer.applied", "cs-overflow")] });
    expect(result.current.eventsLost).toBe(true);
    expect(result.current.steers.at(-1)?.status).toBe("unknown");

    // Subsequent steer sent while dedup is saturated does NOT falsely claim queued.
    await act(async () => { await result.current.steer(root, "post-saturation"); });
    expect(result.current.steers.at(-1)?.status).toBe("unknown");
  });

  it("scopes steer dedup by workspace and workspaceGeneration so same rootSessionId across workspace switches starts clean", async () => {
    vi.useFakeTimers();
    const { result, rerender } = renderHook(
      ({ ws, gen }) => useAgentHub(root, copy.en, ws, gen),
      { initialProps: { ws: "/ws-a", gen: 1 } },
    );
    await tick(0);
    const applied = durableEvent("same-id", "agent.steer.applied", "c-same");
    deliver(1, { opened: true, cursor: "c1" });
    deliver(2, { cursor: applied.cursor, events: [applied] });

    // Switch to workspace B with the EXACT same rootSessionId: dedup must be isolated!
    mocks.startHubEvents.mockResolvedValueOnce(2);
    rerender({ ws: "/ws-b", gen: 2 });
    await tick(0);
    deliver(1, { opened: true, cursor: "c1" }, 2);
    await act(async () => { await result.current.steer(root, "ws-b steer"); });
    expect(result.current.steers.map((s) => s.status)).toEqual(["queued"]);

    // Event with the same id in workspace B is genuinely new in workspace B and MUST apply.
    deliver(2, { cursor: applied.cursor, events: [applied] }, 2);
    expect(result.current.steers.map((s) => s.status)).toEqual(["unknown"]);
  });
});

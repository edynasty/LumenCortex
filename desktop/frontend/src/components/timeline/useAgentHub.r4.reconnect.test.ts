import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentHub } from "./useAgentHub";
import { MAX_AUTO_RECONNECT_ATTEMPTS } from "./useHubStream";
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

const root = "root-r4-wp-a";
let notify: (notice: HubEventNotice) => void;
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const deliver = (stream: number, seq: number, patch: Partial<HubEventNotice>, sessionId = root) => act(() => {
  notify({ sessionId, stream, seq, events: [], ...patch });
});
const durableEvent = (id: string, cursor = id): HostEvent => ({
  id,
  type: "tool.end",
  sessionId: root,
  cursor,
  reliability: "durable",
  schemaVersion: 1,
  at: "2026-12-03T00:00:00Z",
});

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

describe("R4 Workpack A (R3-SOL-01) — Hub Reconnect Budget, Opened/Resync Separation, and Single-Owner Subscription", () => {
  it("exhausts automatic retry budget when streams emit Opened then Resync without useful progress", async () => {
    vi.useFakeTimers();
    let streams = 0;
    mocks.startHubEvents.mockImplementation(async () => {
      const id = ++streams;
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 1, events: [], opened: true, cursor: "end" }), 10);
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 2, events: [], closed: true, reset: true, end: "resync" }), 20);
      return id;
    });

    const { result, unmount } = renderHook(() => useAgentHub(root, copy.en));
    await tick(60_000);
    const firstWindow = streams;
    await tick(60_000);
    const secondWindow = streams;

    expect(firstWindow).toBe(MAX_AUTO_RECONNECT_ATTEMPTS);
    expect(secondWindow).toBe(firstWindow);
    expect(result.current.streamExhausted).toBe(true);
    expect(result.current.view?.root).toBe(root);

    unmount();
    await tick(30_000);
    expect(streams).toBe(secondWindow);
  });

  it("does not reset retry budget on duplicate Opened notices or consecutive Resync loops", async () => {
    vi.useFakeTimers();
    let streams = 0;
    mocks.startHubEvents.mockImplementation(async () => {
      const id = ++streams;
      // Duplicate Opened notices (seq 1 & seq 2) + one event + immediate resync loop!
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 1, events: [], opened: true, cursor: "c1" }), 5);
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 2, events: [], opened: true, cursor: "c1" }), 10);
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 3, events: [durableEvent(`ev-${id}`, `c-${id}`)], cursor: `c-${id}` }), 15);
      window.setTimeout(() => notify({ sessionId: root, stream: id, seq: 4, events: [], closed: true, reset: true, end: "resync" }), 20);
      return id;
    });

    const { result } = renderHook(() => useAgentHub(root, copy.en));
    await tick(120_000);
    const afterFirst = streams;
    await tick(120_000);
    expect(streams).toBe(afterFirst);
    expect(afterFirst).toBeLessThanOrEqual(MAX_AUTO_RECONNECT_ATTEMPTS + 1);
    expect(result.current.streamExhausted).toBe(true);
  });

  it("resets retry budget only after proven useful event progress, preserves applied cursor across exhaustion, and allows single-owner manual reconnect", async () => {
    vi.useFakeTimers();
    const pendingManual = Promise.withResolvers<number>();
    mocks.startHubEvents
      .mockRejectedValueOnce(new Error("fail-1"))
      .mockRejectedValueOnce(new Error("fail-2"))
      .mockResolvedValueOnce(3);

    const { result } = renderHook(() => useAgentHub(root, copy.en));
    await tick(0); // fail 1
    await tick(3_000); // fail 2
    await tick(3_000); // attempt 3 connects
    expect(result.current.streamLive).toBe(true);

    // Opened + real useful event + viewRead promotes applied cursor "c42" AND resets failure budget.
    deliver(3, 1, { opened: true, cursor: "c1" });
    deliver(3, 2, { cursor: "c42", events: [durableEvent("ev-42", "c42")] });
    await tick(200); // refresh promotes applied cursor to "c42"

    // Now non-reset close + repeated transport failures exhaust a FULL budget while preserving applied cursor "c42".
    mocks.startHubEvents.mockRejectedValue(new Error("outage"));
    const callsBeforeOutage = mocks.startHubEvents.mock.calls.length;
    deliver(3, 3, { closed: true, end: "failed", error: "dropped" });
    await tick(120_000);
    expect(mocks.startHubEvents.mock.calls.length - callsBeforeOutage).toBe(MAX_AUTO_RECONNECT_ATTEMPTS);
    expect(result.current.streamExhausted).toBe(true);
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith(root, "c42");

    // Manual reconnect starts a fresh cycle from preserved cursor "c42", and rapid double-clicks do NOT overlap.
    mocks.startHubEvents.mockReturnValueOnce(pendingManual.promise);
    const beforeManual = mocks.startHubEvents.mock.calls.length;
    act(() => {
      result.current.reconnectStream();
      result.current.reconnectStream(); // ignored while first manual connect is in flight
    });
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(beforeManual + 1);
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith(root, "c42");

    await act(async () => {
      pendingManual.resolve(10);
      await pendingManual.promise;
    });
    expect(result.current.streamLive).toBe(true);
    expect(result.current.streamExhausted).toBe(false);
  });

  it("does not inherit exhausted retry budget across workspace generation changes with identical sessionId", async () => {
    vi.useFakeTimers();
    mocks.startHubEvents.mockRejectedValue(new Error("ws-1 broken"));

    const { result, rerender } = renderHook(
      ({ ws, gen }) => (useAgentHub as unknown as (id: string, l: typeof copy.en, ws?: string, gen?: number) => ReturnType<typeof useAgentHub>)(root, copy.en, ws, gen),
      { initialProps: { ws: "/proj-a", gen: 1 } },
    );
    await tick(120_000);
    expect(result.current.streamExhausted).toBe(true);

    // Same rootSessionId in a new workspace generation gets a fresh budget immediately.
    mocks.startHubEvents.mockResolvedValueOnce(20);
    rerender({ ws: "/proj-a", gen: 2 });
    await tick(0);
    expect(result.current.streamLive).toBe(true);
    expect(result.current.streamExhausted).toBe(false);
  });
});

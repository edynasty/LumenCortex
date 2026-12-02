import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentHub } from "./useAgentHub";
import { copy } from "../../lib/i18n/app-copy";
import type { HubCommandOutcome, HubEventNotice } from "../../lib/hub-types";

const mocks = vi.hoisted(() => ({
  hubView: vi.fn(),
  startHubEvents: vi.fn(),
  stopHubEvents: vi.fn(),
  onHubEvent: vi.fn(),
  workerMessages: vi.fn(),
  controlHub: vi.fn(),
  cancelSubtree: vi.fn(),
  eventsHistory: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent }));

let notify: (next: HubEventNotice) => void;
const labels = copy.en;
const root = "s1";

const event = (id: string, type: string, sessionId: string, data: Record<string, unknown> = {}) => ({
  id, type, data, sessionId, reliability: "durable", cursor: id, schemaVersion: 1, at: "2026-12-02T00:00:00Z",
});
const deliver = (stream: number, seq: number, patch: Partial<HubEventNotice>) =>
  act(() => notify({ sessionId: root, stream, seq, events: [], ...patch }));
const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });

beforeEach(() => {
  vi.useFakeTimers();
  vi.resetAllMocks();
  mocks.onHubEvent.mockImplementation(callback => { notify = callback; return () => {}; });
  mocks.startHubEvents.mockResolvedValue(1);
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.hubView.mockResolvedValue({
    root,
    agents: [
      { sessionId: root, runId: "r1", revision: 7 },
      { sessionId: "w1", runId: "r2", revision: 3 },
    ],
    tasks: [],
    cursor: 99,
  });
  mocks.eventsHistory.mockResolvedValue({ events: [], nextCursor: "", hasMore: false });
});
afterEach(() => vi.useRealTimers());

describe("SR-03: steer early-arrival reconciliation without guessing identity", () => {
  // Sol probe #5: unidentified agent.steer.applied arrives BEFORE bridge.controlHub resolves accepted.
  it("marks a steer unknown when an unidentified steer.applied arrives while controlHub is in flight", async () => {
    const deferred = Promise.withResolvers<HubCommandOutcome>();
    mocks.controlHub.mockReturnValueOnce(deferred.promise);

    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    deliver(1, 1, { opened: true, cursor: "c1" });
    await advance(150);

    let pending!: Promise<boolean>;
    act(() => { pending = hub.result.current.steer(root, "check early applied"); });

    // Core emits durable unidentified agent.steer.applied before ControlHub returns accepted.
    deliver(1, 2, {
      events: [event("c2", "agent.steer.applied", root, { requestSeq: 1, steerSeq: 1 })],
      cursor: "c2",
    });

    await act(async () => {
      deferred.resolve({ status: "accepted", verb: "steer", commandId: "", expectedRevision: 7, revision: 8, note: "queued" } as HubCommandOutcome);
      expect(await pending).toBe(true);
    });

    expect(hub.result.current.steers).toHaveLength(1);
    expect(hub.result.current.steers[0].status).toBe("unknown");
  });

  // Stream reset / onLost arrives while steer is in flight -> steer must resolve as unknown, not queued.
  it("marks an in-flight steer unknown if stream events are lost before controlHub resolves", async () => {
    const deferred = Promise.withResolvers<HubCommandOutcome>();
    mocks.controlHub.mockReturnValueOnce(deferred.promise);

    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    deliver(1, 1, { opened: true, cursor: "c1" });
    await advance(150);

    let pending!: Promise<boolean>;
    act(() => { pending = hub.result.current.steer(root, "in flight across reset"); });

    deliver(1, 2, { closed: true, end: "resync", reset: true, cursor: "c9" });

    await act(async () => {
      deferred.resolve({ status: "accepted", verb: "steer", commandId: "", expectedRevision: 7, revision: 8, note: "queued" } as HubCommandOutcome);
      expect(await pending).toBe(true);
    });

    expect(hub.result.current.steers).toHaveLength(1);
    expect(hub.result.current.steers[0].status).toBe("unknown");
  });

  // A subsequent new steer sent AFTER an earlier unidentified applied starts cleanly as queued.
  it("keeps a subsequent steer queued after an earlier unidentified applied without inheriting unknown", async () => {
    const first = Promise.withResolvers<HubCommandOutcome>();
    mocks.controlHub
      .mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce({ status: "accepted", verb: "steer", note: "queued" });

    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    deliver(1, 1, { opened: true, cursor: "c1" });
    await advance(150);

    let p1!: Promise<boolean>;
    act(() => { p1 = hub.result.current.steer(root, "first steer"); });
    deliver(1, 2, { events: [event("c2", "agent.steer.applied", root, { requestSeq: 1, steerSeq: 1 })], cursor: "c2" });
    await act(async () => {
      first.resolve({ status: "accepted", verb: "steer", note: "queued" } as HubCommandOutcome);
      await p1;
    });
    expect(hub.result.current.steers.map(s => s.status)).toEqual(["unknown"]);

    // Second steer sent AFTER the earlier applied event: fresh commandId, no new applied event -> queued!
    await act(async () => {
      expect(await hub.result.current.steer(root, "second steer")).toBe(true);
    });
    expect(hub.result.current.steers.map(s => s.status)).toEqual(["unknown", "queued"]);
    expect(hub.result.current.steers[0].commandId).not.toBe(hub.result.current.steers[1].commandId);
  });

  // Multi-session isolation: unidentified applied on root must NOT mark worker w1's in-flight steer unknown.
  it("isolates early unidentified steer.applied per session", async () => {
    const deferred = Promise.withResolvers<HubCommandOutcome>();
    mocks.controlHub.mockReturnValueOnce(deferred.promise);

    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    deliver(1, 1, { opened: true, cursor: "c1" });
    await advance(150);

    let pending!: Promise<boolean>;
    act(() => { pending = hub.result.current.steer("w1", "worker steer"); });

    // Unidentified applied event is for root (s1), NOT w1!
    deliver(1, 2, { events: [event("c2", "agent.steer.applied", root, { requestSeq: 1, steerSeq: 1 })], cursor: "c2" });

    await act(async () => {
      deferred.resolve({ status: "accepted", verb: "steer", note: "queued" } as HubCommandOutcome);
      expect(await pending).toBe(true);
    });

    expect(hub.result.current.steers).toHaveLength(1);
    expect(hub.result.current.steers[0]).toMatchObject({ sessionId: "w1", status: "queued" });
  });

  // Session switch resets steers and per-session early-applied tracking cleanly.
  it("clears steers and early-applied state when rootSessionId changes", async () => {
    mocks.controlHub.mockResolvedValue({ status: "accepted", verb: "steer", note: "queued" });
    const hub = renderHook(({ id }) => useAgentHub(id, labels), { initialProps: { id: root } });
    await advance(0);
    deliver(1, 1, { opened: true, cursor: "c1" });
    await advance(150);
    await act(async () => { await hub.result.current.steer(root, "old session steer"); });
    expect(hub.result.current.steers).toHaveLength(1);

    hub.rerender({ id: "s2" });
    expect(hub.result.current.steers).toEqual([]);
  });
});

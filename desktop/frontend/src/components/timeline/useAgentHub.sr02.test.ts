import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAgentHub } from "./useAgentHub";
import { copy } from "../../lib/i18n/app-copy";
import type { HubEventNotice, WorkerMessage } from "../../lib/hub-types";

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

const event = (id: string, type: string, data: Record<string, unknown> = {}) => ({
  id, type, data, sessionId: root, reliability: "durable", cursor: id, schemaVersion: 1, at: "2026-12-02T00:00:00Z",
});
const msg = (seq: number, body: string): WorkerMessage => ({
  seq, id: `m-${seq}`, rootSessionId: root, sender: root, recipient: "w1", body, sentAt: "2026-12-02T00:00:00Z",
});
const deliver = (stream: number, seq: number, patch: Partial<HubEventNotice>) =>
  act(() => notify({ sessionId: root, stream, seq, events: [], ...patch }));
const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });

beforeEach(() => {
  vi.useFakeTimers();
  vi.resetAllMocks();
  mocks.onHubEvent.mockImplementation(callback => { notify = callback; return () => {}; });
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.hubView.mockResolvedValue({ root, agents: [{ sessionId: root, runId: "r1", revision: 7 }], tasks: [], cursor: 99 });
  mocks.controlHub.mockResolvedValue({ status: "accepted", verb: "steer", note: "queued" });
  mocks.eventsHistory.mockResolvedValue({ events: [], nextCursor: "", hasMore: false });
});
afterEach(() => vi.useRealTimers());

describe("SR-02: Hub stream recovery, worker message pagination, and trailing notice loss", () => {
  // B1 (Sol probe #4): initial StartHubEvents failure must schedule bounded backoff reconnect and recover.
  it("retries StartHubEvents with bounded backoff after an initial subscribe failure", async () => {
    mocks.startHubEvents
      .mockRejectedValueOnce(new Error("window context not ready"))
      .mockResolvedValueOnce(2);

    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(1);
    expect(hub.result.current.streamLive).toBe(false);
    expect(hub.result.current.error).toContain("window context not ready");

    // Poll runs at 3s (> 1s initial backoff) -> retries StartHubEvents and recovers to live.
    await advance(3500);
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(2);
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith(root, "");
    expect(hub.result.current.streamLive).toBe(true);
    expect(hub.result.current.error).toBe("");
  });

  // B1 backoff growth: repeated StartHubEvents failures do not spin on every poll; delay doubles (1s, 2s, 4s).
  it("backs off exponentially across consecutive StartHubEvents failures without duplicate subscribes", async () => {
    mocks.startHubEvents
      .mockRejectedValueOnce(new Error("fail-1")) // t=0 -> next retry at t=1000
      .mockRejectedValueOnce(new Error("fail-2")) // t=3000 -> next retry at t=5000 (delay 2s)
      .mockRejectedValueOnce(new Error("fail-3")) // t=6000 -> next retry at t=10000 (delay 4s)
      .mockResolvedValueOnce(4);

    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(1);

    await advance(3000); // t=3000: retry #2 (fails -> next at t=5000)
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(2);

    await advance(3000); // t=6000: retry #3 (fails -> next at t=10000)
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(3);

    await advance(3000); // t=9000 (< 10000): must NOT retry yet!
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(3);

    await advance(3000); // t=12000 (>= 10000): retry #4 succeeds!
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(4);
    expect(hub.result.current.streamLive).toBe(true);
  });

  // B3: WorkerMessage pagination failure on page 2 must NOT lose page 1 messages or jump past unapplied data,
  // and subsequent polls after cursor advance must NOT wipe earlier messages.
  it("preserves page 1 worker messages when page 2 fails and does not wipe them on subsequent polls", async () => {
    mocks.startHubEvents.mockResolvedValue(1);
    mocks.workerMessages
      .mockResolvedValueOnce({ messages: [msg(1, "first"), msg(2, "second")], cursor: 2, hasMore: true })
      .mockRejectedValueOnce(new Error("page 2 transient failure"))
      .mockResolvedValueOnce({ messages: [msg(3, "third")], cursor: 3, hasMore: false })
      .mockResolvedValue({ messages: [], cursor: 3, hasMore: false });

    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);

    // Page 1 succeeded before page 2 failed: page 1 messages must not be lost!
    expect(hub.result.current.messages.map(m => m.seq)).toEqual([1, 2]);
    expect(hub.result.current.error).toContain("page 2 transient failure");

    // Wait for readRetryAt(3000ms) -> next 2s poll at t=4000ms retries from cursor 2 and appends page 2.
    await advance(4500);
    expect(mocks.workerMessages).toHaveBeenNthCalledWith(3, root, 2);
    expect(hub.result.current.messages.map(m => m.seq)).toEqual([1, 2, 3]);

    // Subsequent poll at cursor 3 returns empty page -> must keep [1, 2, 3] intact!
    await advance(2500);
    expect(hub.result.current.messages.map(m => m.seq)).toEqual([1, 2, 3]);
  });

  // B4: Trailing notice loss on a quiet live stream (no subsequent seq arrives to show a hole):
  // periodic reconciliation checks durable events.history after the applied cursor and recovers
  // a dropped trailing agent.steer.applied notice (never stuck at queued, never faking applied).
  it("recovers a silently dropped trailing steer.applied notice from durable history", async () => {
    mocks.startHubEvents.mockResolvedValue(1);
    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    deliver(1, 1, { opened: true, cursor: "c1" });
    await advance(150);

    await act(async () => {
      expect(await hub.result.current.steer(root, "check trailing loss")).toBe(true);
    });
    const commandId: string = mocks.controlHub.mock.calls[0][0].commandId;
    expect(hub.result.current.steers.find(s => s.commandId === commandId)?.status).toBe("queued");

    // Notice seq 2 (agent.steer.applied at c2) is silently lost; NO seq 3 arrives.
    // Core's durable history after c1 has the unidentified applied steer event.
    mocks.eventsHistory.mockResolvedValueOnce({
      events: [event("c2", "agent.steer.applied", { requestSeq: 1, steerSeq: 1 })],
      nextCursor: "c2",
      hasMore: false,
    });

    // Advance to live reconcile tick -> history reconciliation catches the dropped trailing event.
    await advance(30000);
    expect(mocks.eventsHistory).toHaveBeenCalledWith(root, "c1", 200);
    expect(hub.result.current.steers.find(s => s.commandId === commandId)?.status).toBe("unknown");
  });

  // B4 (history reset on trailing reconcile): if eventsHistory reports reset, mark steers unknown and eventsLost=true.
  it("marks queued steers unknown and eventsLost when trailing history reconciliation hits cursor reset", async () => {
    mocks.startHubEvents.mockResolvedValue(1);
    const hub = renderHook(() => useAgentHub(root, labels));
    await advance(0);
    deliver(1, 1, { opened: true, cursor: "c1" });
    await advance(150);

    await act(async () => {
      expect(await hub.result.current.steer(root, "check reset")).toBe(true);
    });
    const commandId: string = mocks.controlHub.mock.calls[0][0].commandId;

    mocks.eventsHistory.mockResolvedValueOnce({
      events: [],
      nextCursor: "",
      hasMore: false,
      reset: "retention",
    });

    await advance(30000);
    expect(hub.result.current.eventsLost).toBe(true);
    expect(hub.result.current.steers.find(s => s.commandId === commandId)?.status).toBe("unknown");
  });
});

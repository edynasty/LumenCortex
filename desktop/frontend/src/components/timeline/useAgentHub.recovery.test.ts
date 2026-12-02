import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useAgentHub } from "./useAgentHub";
import { copy } from "../../lib/i18n/app-copy";
import type { HubEventNotice } from "../../lib/hub-types";

// HB-D02 (independent review 10-cursor-negative): a lost `agent.steer.applied` notice is not covered by
// a later notice or a successful view read, because the view holds no steer state. The stream replays
// history after the applied cursor; when it cannot, the panel says the stream-only state is unknown.
// The transport here only injects lost deliveries; the real Host notice shape is HB-D03's concern.

const mocks = vi.hoisted(() => ({
  hubView: vi.fn(), startHubEvents: vi.fn(), stopHubEvents: vi.fn(), onHubEvent: vi.fn(),
  workerMessages: vi.fn(), controlHub: vi.fn(), cancelSubtree: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent }));

let notify: (next: HubEventNotice) => void;
const labels = copy.en;
const root = "s1";
const event = (id: string, type: string, data: Record<string, unknown> = {}) => ({
  id, type, data, sessionId: root, reliability: "durable", cursor: id, schemaVersion: 1, at: "2026-12-02T00:00:00Z",
});
const deliver = (stream: number, seq: number, patch: Partial<HubEventNotice>) =>
  act(() => notify({ sessionId: root, stream, seq, events: [], ...patch }));
const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });

beforeEach(() => {
  vi.useFakeTimers();
  vi.resetAllMocks();
  mocks.onHubEvent.mockImplementation(callback => { notify = callback; return () => {}; });
  mocks.startHubEvents.mockResolvedValueOnce(1).mockResolvedValueOnce(2).mockResolvedValueOnce(3);
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.hubView.mockResolvedValue({ root, agents: [{ sessionId: root, runId: "r1", revision: 7 }], tasks: [], cursor: 99 });
  mocks.controlHub.mockResolvedValue({ status: "accepted", verb: "steer", note: "queued" });
});
afterEach(() => vi.useRealTimers());

async function sendSteer() {
  const hub = renderHook(() => useAgentHub(root, labels));
  await advance(0);
  deliver(1, 1, { opened: true, cursor: "c1" });
  await advance(150);
  await act(async () => { expect(await hub.result.current.steer(root, "inspect the rollback")).toBe(true); });
  const commandId: string = mocks.controlHub.mock.calls[0][0].commandId;
  return { hub, commandId };
}

it("replays the lost applied steer instead of resuming past it after a view read", async () => {
  const { hub, commandId } = await sendSteer();
  // Seq 2 (agent.steer.applied at c2) never arrives; seq 3 (tool.end at c3) does.
  deliver(1, 3, { events: [event("c3", "tool.end")], cursor: "c3" });
  await advance(150);
  expect(mocks.startHubEvents).toHaveBeenLastCalledWith(root, "c1");
  // The old stream's close is ignored; the replay delivers the history after c1.
  deliver(1, 4, { closed: true, end: "failed", error: "transport lost", cursor: "c3" });
  deliver(2, 1, {
    opened: true, cursor: "c3",
    events: [event("c2", "agent.steer.applied", { commandId, steerSeq: 1 }), event("c3", "tool.end")],
  });
  await advance(150);
  const row = hub.result.current.steers.find(value => value.commandId === commandId);
  expect(row?.status).toBe("applied");
  expect(hub.result.current.eventsLost).toBe(false);
  expect(mocks.startHubEvents).toHaveBeenCalledTimes(2);
});

it("marks a queued steer unknown, and says events were lost, when the stream resets", async () => {
  const { hub, commandId } = await sendSteer();
  deliver(1, 2, { closed: true, end: "resync", reset: true, cursor: "c9" });
  await advance(150);
  const row = hub.result.current.steers.find(value => value.commandId === commandId);
  expect(row?.status).toBe("unknown");
  expect(hub.result.current.eventsLost).toBe(true);
});

// HB-D03: Core's durable agent.steer.applied carries steerSeq and requestSeq but no commandId (the
// payload below is the one the real Host delivered in the review's 13-steer-host-negative.log). The row
// stops saying "queued" and is not claimed applied: which steer was applied is not known.
it("marks the session's queued steer unknown on an applied steer Core does not identify", async () => {
  const { hub, commandId } = await sendSteer();
  deliver(1, 2, { events: [event("c2", "agent.steer.applied", { requestSeq: 1, steerSeq: 1 })], cursor: "c2" });
  await advance(150);
  const row = hub.result.current.steers.find(value => value.commandId === commandId);
  expect(row?.status).toBe("unknown");
  expect(hub.result.current.steers).toHaveLength(1);
});

it("adds a replayed output event once", async () => {
  const hub = renderHook(() => useAgentHub(root, labels));
  await advance(0);
  deliver(1, 1, { opened: true, cursor: "c1" });
  await advance(150);
  const output = event("c2", "tool.output", { text: "line" });
  deliver(1, 2, { events: [output], cursor: "c2" });
  deliver(1, 4, { events: [event("c4", "tool.end")], cursor: "c4" });
  deliver(2, 1, { opened: true, cursor: "c4", events: [output, event("c4", "tool.end")] });
  await advance(150);
  expect(hub.result.current.output.map(row => row.id)).toEqual(["c2"]);
});

// HB-D06 / HBS08-NEON-F03: the Timeline task's Stop shows Core's StopOutcome instead of dropping it.
it.each([
  [{ requested: [], elsewhere: ["w1"], changed: [], unknown: [], truncated: false }, labels.taskStopElsewhere.replace("{count}", "1"), "info"],
  [{ requested: ["w1"], elsewhere: [], changed: ["w2"], unknown: [], truncated: false }, labels.taskStopChanged.replace("{count}", "1"), "info"],
  [{ requested: [], elsewhere: [], changed: [], unknown: ["w1"], truncated: false }, labels.taskStopUnknown.replace("{count}", "1"), "danger"],
  [{ requested: ["w1"], elsewhere: [], changed: [], unknown: [], truncated: true }, labels.taskStopTruncated, "danger"],
  [{ requested: [], elsewhere: [], changed: [], unknown: [], truncated: false }, labels.taskStopNone, "info"],
])("shows a worker Stop's outcome %#", async (outcome, text, tone) => {
  mocks.cancelSubtree.mockResolvedValue(outcome);
  const hub = renderHook(() => useAgentHub(root, labels));
  await advance(0);
  await act(async () => { expect(await hub.result.current.cancelWorker("w1")).toBe(true); });
  expect(hub.result.current.stopNotice).toEqual({ tone, text });
  // A request alone is not a stop, and needs no notice: the re-read view shows when the run ends.
  mocks.cancelSubtree.mockResolvedValue({ requested: ["w1"], elsewhere: [], changed: [], unknown: [], truncated: false });
  await act(async () => { await hub.result.current.cancelWorker("w1"); });
  expect(hub.result.current.stopNotice).toBeNull();
});

// HBS08-NEON-F06: with no live stream the view polls; one failed read no longer stops the poll for good.
it("keeps polling the view after a failed read, backing off, and clears the error once it reads", async () => {
  mocks.startHubEvents.mockReset().mockResolvedValue(0); // a host without a stream: the panel polls
  mocks.hubView.mockReset()
    .mockRejectedValueOnce(new Error("transient"))
    .mockRejectedValueOnce(new Error("transient"))
    .mockResolvedValue({ root, agents: [], tasks: [], cursor: 1 });
  const hub = renderHook(() => useAgentHub(root, labels));
  await advance(0);
  expect(hub.result.current.error).toContain("transient");
  // The first retry waits 3 s (read at 3 s), the second 6 s (no read at 6 s, a read at 9 s).
  await advance(3000);
  expect(mocks.hubView).toHaveBeenCalledTimes(2);
  await advance(3000);
  expect(mocks.hubView).toHaveBeenCalledTimes(2);
  await advance(3000);
  expect(mocks.hubView).toHaveBeenCalledTimes(3);
  expect(hub.result.current.error).toBe("");
  expect(hub.result.current.view).toEqual({ root, agents: [], tasks: [], cursor: 1 });
});

import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { HubEventNotice } from "../../lib/hub-types";
import { useHubStream } from "./useHubStream";

// The applied-cursor boundary of the Hub stream (DT04 §12.1): what the page resumes is only what a
// successful read of Core's view covered, never what the backend processed or the page merely received.

const mocks = vi.hoisted(() => ({ startHubEvents: vi.fn(), stopHubEvents: vi.fn(), onHubEvent: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent }));

let listeners: Array<(notice: HubEventNotice) => void>;
let nextStream: number;
let starts: Array<{ resolve: (id: number) => void }>;

function deliver(notice: Partial<HubEventNotice> & { stream: number; seq: number }) {
  for (const listener of [...listeners]) listener({ sessionId: "s1", events: [], ...notice });
}

const event = (n: number) => ({ id: `e${n}`, type: "tool.end", schemaVersion: 1, reliability: "durable", at: "2026-12-02T00:00:00Z", cursor: `c${n}` });

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset();
  listeners = [];
  nextStream = 0;
  starts = [];
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.onHubEvent.mockImplementation((callback: (notice: HubEventNotice) => void) => {
    listeners.push(callback);
    return () => { listeners = listeners.filter(listener => listener !== callback); };
  });
  // Each start answers only when the test says so, with the next stream number.
  mocks.startHubEvents.mockImplementation(() => {
    const { promise, resolve } = Promise.withResolvers<number>();
    starts.push({ resolve });
    return promise;
  });
});

function setup(sessionId = "s1") {
  const handlers = { onNotice: vi.fn(), onMissed: vi.fn(), onLost: vi.fn(), onEnd: vi.fn(), onError: vi.fn() };
  const hook = renderHook(({ id }) => useHubStream(id, "off", handlers), { initialProps: { id: sessionId } });
  return { handlers, hook };
}

/** Starts the stream through the first view read and answers the start with a new stream number. */
async function open(hook: ReturnType<typeof setup>["hook"], token?: ReturnType<ReturnType<typeof useHubStream>["beginRead"]>) {
  act(() => hook.result.current.viewRead(token));
  const id = ++nextStream;
  await act(async () => { starts[starts.length - 1].resolve(id); });
  return id;
}

/** A successful read of Core's view: begun now, finished now. */
function read(hook: ReturnType<typeof setup>["hook"]) {
  const token = hook.result.current.beginRead();
  act(() => hook.result.current.viewRead(token));
}

function closeStream(stream: number, seq: number, extra: Partial<HubEventNotice> = {}) {
  act(() => deliver({ stream, seq, closed: true, cursor: "c99", error: "ended", ...extra }));
}

describe("useHubStream: applied cursor", () => {
  it("resumes the cursor a successful read covered, not the one the backend processed", async () => {
    const { hook } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    read(hook);
    // Taken after the last read: received, not applied.
    act(() => deliver({ stream, seq: 2, cursor: "c5", events: [event(5)] }));
    closeStream(stream, 3);
    act(() => hook.result.current.viewRead());
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c1");
  });

  it("promotes nothing when the read the notice asked for fails", async () => {
    const { hook } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    read(hook);
    act(() => deliver({ stream, seq: 2, cursor: "c7", events: [event(7)], refresh: true }));
    // The refresh read begins and fails: viewRead is never called with its token.
    hook.result.current.beginRead();
    closeStream(stream, 3);
    act(() => hook.result.current.viewRead());
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c1");
  });

  // HB-D02: Core's view does not hold what only the stream carries (a steer's applied state, output), so
  // a later notice or view read never covers a notice the page did not apply: the stream is replaced by
  // one replaying history after the applied cursor, and nothing later of the broken stream is taken.
  it("replays history after the applied cursor when a notice could not be applied", async () => {
    const { hook, handlers } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    read(hook);
    handlers.onNotice.mockImplementationOnce(() => { throw new Error("state update failed"); });
    act(() => deliver({ stream, seq: 2, cursor: "c4", events: [event(4)] }));
    expect(handlers.onMissed).toHaveBeenCalledTimes(1);
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c1");
    // A later notice of the broken stream is neither applied nor taken, and a read promotes nothing past c1.
    act(() => deliver({ stream, seq: 3, cursor: "c6", events: [event(6)] }));
    expect(handlers.onNotice).toHaveBeenCalledTimes(2);
    read(hook);
    expect(hook.result.current.beginRead().cursor).toBe("c1");
    // The replay stream re-delivers both events; once applied and read, c6 is the applied cursor.
    const replay = ++nextStream;
    await act(async () => { starts[starts.length - 1].resolve(replay); });
    act(() => deliver({ stream: replay, seq: 1, opened: true, cursor: "c6", events: [event(4), event(6)] }));
    expect(handlers.onNotice).toHaveBeenLastCalledWith(expect.objectContaining({ stream: replay, events: [event(4), event(6)] }));
    read(hook);
    closeStream(replay, 2);
    act(() => hook.result.current.viewRead());
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c6");
    expect(handlers.onLost).not.toHaveBeenCalled();
  });

  it("replays history when a notice number is missing, without applying the notice after the hole", async () => {
    const { hook, handlers } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    expect(handlers.onMissed).not.toHaveBeenCalled();
    act(() => deliver({ stream, seq: 3, cursor: "c9", events: [event(9)] }));
    expect(handlers.onMissed).toHaveBeenCalledTimes(1);
    expect(handlers.onNotice).toHaveBeenCalledTimes(1);
    // No read promoted c1 yet: the replay starts after the last notice taken without a hole.
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c1");
  });

  it("reports the events lost, and carries on, past the resync bound", async () => {
    const { hook, handlers } = setup();
    let stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    read(hook);
    for (let attempt = 0; attempt < 3; attempt++) {
      act(() => deliver({ stream, seq: 3, cursor: "c9", events: [event(9)] }));
      stream = ++nextStream;
      await act(async () => { starts[starts.length - 1].resolve(stream); });
      act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    }
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(4);
    expect(handlers.onLost).not.toHaveBeenCalled();
    act(() => deliver({ stream, seq: 3, cursor: "c9", events: [event(9)] }));
    expect(handlers.onLost).toHaveBeenCalledTimes(1);
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(4);
    // The notice after the hole is applied and taken: the panel says the events are lost, not caught up.
    expect(handlers.onNotice).toHaveBeenLastCalledWith(expect.objectContaining({ seq: 3, cursor: "c9" }));
    expect(hook.result.current.beginRead().cursor).toBe("c9");
  });

  it("reports the events lost when a hole comes before any cursor was taken", async () => {
    const { hook, handlers } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 2, cursor: "c5", events: [event(5)] }));
    expect(handlers.onLost).toHaveBeenCalledTimes(1);
    expect(mocks.startHubEvents).toHaveBeenCalledTimes(1);
  });

  it("takes a repaired gap like any notice: applied only after the read", async () => {
    const { hook, handlers } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    read(hook);
    act(() => deliver({ stream, seq: 2, cursor: "c20", gap: { lost: 4 }, repaired: true, events: [event(20)] }));
    expect(handlers.onNotice).toHaveBeenLastCalledWith(expect.objectContaining({ repaired: true, gap: { lost: 4 } }));
    expect(hook.result.current.beginRead().cursor).toBe("c20");
    read(hook);
    closeStream(stream, 3);
    act(() => hook.result.current.viewRead());
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c20");
  });

  it("starts at the end after a reset, even when a read begun before it finishes later", async () => {
    const { hook, handlers } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    act(() => deliver({ stream, seq: 2, cursor: "c3", events: [event(3)] }));
    const before = hook.result.current.beginRead();
    closeStream(stream, 3, { end: "resync", reset: true });
    act(() => hook.result.current.viewRead(before));
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "");
    // Nothing between the reset and the new stream's end is replayed.
    expect(handlers.onLost).toHaveBeenCalledTimes(1);
  });
});

describe("useHubStream: streams", () => {
  it("ignores a late notice of the stream it replaced", async () => {
    const { hook, handlers } = setup();
    const first = await open(hook);
    act(() => deliver({ stream: first, seq: 1, opened: true, cursor: "c1" }));
    read(hook);
    closeStream(first, 2);
    act(() => hook.result.current.viewRead());
    const second = ++nextStream;
    await act(async () => { starts[1].resolve(second); });
    handlers.onNotice.mockClear();
    handlers.onEnd.mockClear();
    act(() => deliver({ stream: second, seq: 1, opened: true, cursor: "c1" }));
    act(() => deliver({ stream: first, seq: 3, cursor: "c50", events: [event(50)] }));
    act(() => deliver({ stream: first, seq: 4, closed: true, error: "late" }));
    expect(handlers.onNotice).toHaveBeenCalledTimes(1);
    expect(handlers.onEnd).not.toHaveBeenCalled();
    expect(hook.result.current.live).toBe(true);
    expect(hook.result.current.beginRead().cursor).toBe("c1");
  });

  it("holds notices that arrive before the start answers and keeps only its own stream's", async () => {
    const { hook, handlers } = setup();
    act(() => hook.result.current.viewRead());
    // A stream of an earlier mount (number 1) and this start's stream (number 2) both deliver first.
    act(() => deliver({ stream: 1, seq: 7, cursor: "c70", events: [event(70)] }));
    act(() => deliver({ stream: 2, seq: 1, opened: true, cursor: "c2" }));
    expect(handlers.onNotice).not.toHaveBeenCalled();
    await act(async () => { starts[0].resolve(2); });
    expect(handlers.onNotice).toHaveBeenCalledTimes(1);
    expect(handlers.onNotice).toHaveBeenCalledWith(expect.objectContaining({ stream: 2, opened: true }));
    expect(handlers.onMissed).not.toHaveBeenCalled();
    expect(hook.result.current.beginRead().cursor).toBe("c2");
  });

  it("starts another session at the end and ignores the previous session's notices", async () => {
    const { hook, handlers } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    read(hook);
    hook.rerender({ id: "s2" });
    handlers.onNotice.mockClear();
    act(() => deliver({ stream, seq: 2, cursor: "c4", events: [event(4)] }));
    expect(handlers.onNotice).not.toHaveBeenCalled();
    expect(hook.result.current.beginRead()).toMatchObject({ session: "s2", cursor: "" });
    act(() => hook.result.current.viewRead());
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s2", "");
  });

  it("stops the window's stream on unmount and handles nothing delivered after it", async () => {
    const { hook, handlers } = setup();
    const stream = await open(hook);
    act(() => deliver({ stream, seq: 1, opened: true, cursor: "c1" }));
    hook.unmount();
    expect(mocks.stopHubEvents).toHaveBeenCalled();
    handlers.onNotice.mockClear();
    deliver({ stream, seq: 2, cursor: "c2", events: [event(2)] });
    expect(handlers.onNotice).not.toHaveBeenCalled();
  });
});

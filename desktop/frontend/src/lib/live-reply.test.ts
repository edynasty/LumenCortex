import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReplyNotice } from "../types";
import { applyReply, NO_REPLIES, settleReplies, type LiveReplies } from "./live-reply";
import { createLiveReplies } from "./live-reply-store";

type Step = Omit<ReplyNotice, "sessionId"> & { at?: number };

function play(steps: Step[], from: LiveReplies = NO_REPLIES): LiveReplies {
  return steps.reduce((state, { at = 1000, ...notice }) => applyReply(state, { sessionId: "s", ...notice }, at), from);
}
const shown = (state: LiveReplies) => state.answers.map(({ attempt, text, seq }) => ({ attempt, text, seq }));

describe("applyReply", () => {
  it("continues an answer, and starts over with another attempt", () => {
    const first = play([{ kind: "open", at: 0 }, { kind: "append", attempt: 1, text: "Hel" }, { kind: "append", attempt: 1, text: "lo" }]);
    expect(shown(first)).toEqual([{ attempt: 1, text: "Hello", seq: undefined }]);
    expect(shown(play([{ kind: "append", attempt: 2, text: "Again" }], first))).toEqual([{ attempt: 2, text: "Again", seq: undefined }]);
  });

  it("tells of a row whose answer had nothing to show, so that its tool calls are loaded", () => {
    const state = play([{ kind: "open", at: 0 }, { kind: "stored", attempt: 1, seq: 7 }]);
    expect(shown(state)).toEqual([]);
    expect(state.storedThrough).toBe(7);
  });

  it("withdraws only the attempt a reset names", () => {
    const two = play([{ kind: "open", at: 0 }, { kind: "append", attempt: 2, text: "new" }]);
    expect(shown(play([{ kind: "reset", attempt: 1 }], two))).toHaveLength(1);
    expect(shown(play([{ kind: "reset", attempt: 2 }], two))).toEqual([]);
  });

  it("keeps a stored answer until its row is loaded, while the next one is written", () => {
    const state = play([
      { kind: "open", at: 0 }, { kind: "append", attempt: 1, text: "One" }, { kind: "stored", attempt: 1, seq: 7 },
      { kind: "append", attempt: 2, text: "Two" },
    ]);
    expect(shown(state)).toEqual([{ attempt: 1, text: "One", seq: 7 }, { attempt: 2, text: "Two", seq: undefined }]);
    expect(settleReplies(state, 6)).toBe(state);
    expect(shown(settleReplies(state, 7))).toEqual([{ attempt: 2, text: "Two", seq: undefined }]);
  });

  it("lets the row go on where the answer stood, whichever of the two came first", () => {
    const early = settleReplies(play([{ kind: "open", at: 0 }, { kind: "append", attempt: 3, text: "x" }]), 9);
    expect(shown(early)).toHaveLength(1); // the row is not known to be this answer yet
    const told = settleReplies(play([{ kind: "stored", attempt: 3, seq: 9 }], early), 9);
    expect(told.answers).toEqual([]);
    expect(told.landed).toEqual([{ seq: 9, attempt: 3, thoughtMs: undefined }]);
  });

  it("drops the unfinished answer when the stream ends or opens anew, never a stored one", () => {
    const state = play([
      { kind: "open", at: 0 }, { kind: "append", attempt: 1, text: "One" }, { kind: "stored", attempt: 1, seq: 7 },
      { kind: "append", attempt: 2, text: "Tw" }, { kind: "closed" },
    ]);
    expect(shown(state)).toEqual([{ attempt: 1, text: "One", seq: 7 }]);
    expect(play([{ kind: "append", attempt: 2, text: "late" }], state)).toBe(state);
    const reopened = play([{ kind: "open", at: 5000 }, { kind: "append", attempt: 2, text: "Two so far", at: 5010 }, { kind: "append", attempt: 2, text: " and on", at: 5400 }], state);
    expect(shown(reopened).map((answer) => answer.text)).toEqual(["One", "Two so far and on"]);
    expect(reopened.answers[1].caughtUp).toBe("Two so far".length);
  });

  it("times a thought it saw begin, and no other", () => {
    const seen = play([
      { kind: "open", at: 0 }, { kind: "append", attempt: 1, thought: "Hm", at: 1000 }, { kind: "append", attempt: 1, thought: "m", at: 4000 },
      { kind: "append", attempt: 1, text: "So", at: 13_000 }, { kind: "append", attempt: 1, text: " it is", at: 20_000 },
    ]);
    expect(seen.answers[0].thoughtMs).toBe(12_000);
    const joined = play([{ kind: "open", at: 0 }, { kind: "append", attempt: 1, thought: "Hm", at: 10 }, { kind: "append", attempt: 1, text: "So", at: 9000 }]);
    expect(joined.answers[0].thoughtMs).toBeUndefined();
  });
});

describe("live replies of a window", () => {
  const watch = vi.fn<(generation: number, ids: string[]) => Promise<void>>();
  const settled = () => vi.advanceTimersByTimeAsync(0);
  const sets = () => watch.mock.calls.map(([, ids]) => [...ids].sort());

  beforeEach(() => { vi.useFakeTimers(); watch.mockReset().mockResolvedValue(undefined); });
  afterEach(() => { vi.useRealTimers(); });
  const create = () => createLiveReplies({ watch, now: () => Date.now() });

  it("follows the union of what its views show, and asks once per change", async () => {
    const live = create();
    const leaveA = live.follow(1, "a");
    const leaveB = live.follow(1, "b");
    const leaveOtherB = live.follow(1, "b");
    await settled();
    leaveB();
    await settled();
    leaveA();
    live.follow(1, "c");
    await settled();
    leaveOtherB();
    await settled();
    expect(sets()).toEqual([["a", "b"], ["b", "c"], ["c"]]);
  });

  it("forgets a thread that was left, and starts clean when it is opened again", async () => {
    const live = create();
    const leave = live.follow(1, "a");
    await settled();
    live.apply({ sessionId: "a", kind: "open" });
    live.apply({ sessionId: "a", kind: "append", attempt: 1, text: "half" });
    leave();
    await settled();
    expect(live.read("a").answers).toEqual([]);
    live.follow(1, "a");
    await settled();
    live.apply({ sessionId: "a", kind: "append", attempt: 1, text: "from the stream before" });
    expect(live.read("a").answers).toEqual([]);
    expect(sets()).toEqual([["a"], [], ["a"]]);
  });

  it("does not follow the threads of a project the window has left", async () => {
    const live = create();
    live.follow(1, "old");
    live.follow(2, "new");
    await settled();
    expect(watch.mock.calls).toEqual([[2, ["new"]]]);
  });

  it("opens a stream that ended again while the thread runs, waiting longer each time", async () => {
    const live = create();
    live.follow(1, "a");
    live.setRunning("a", true);
    await settled();
    watch.mockRejectedValue(new Error("no host"));
    live.apply({ sessionId: "a", kind: "closed" });
    await vi.advanceTimersByTimeAsync(999);
    expect(watch).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(watch).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1999);
    expect(watch).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(watch).toHaveBeenCalledTimes(3);
    live.setRunning("a", false);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(watch).toHaveBeenCalledTimes(3);
    live.setRunning("a", true);
    await settled();
    expect(watch).toHaveBeenCalledTimes(4);
  });

  it("tells the transcript of an answer that comes, lands or goes, not of every piece of its text", async () => {
    const live = create();
    live.follow(1, "a");
    await settled();
    live.apply({ sessionId: "a", kind: "open" });
    live.apply({ sessionId: "a", kind: "append", attempt: 1, text: "a" });
    const outline = live.outline("a");
    live.apply({ sessionId: "a", kind: "append", attempt: 1, text: "b" });
    expect(live.outline("a")).toBe(outline);
    live.apply({ sessionId: "a", kind: "stored", attempt: 1, seq: 4 });
    expect(live.outline("a")).toEqual([{ attempt: 1, seq: 4 }]);
    live.settle("a", 4);
    expect(live.outline("a")).toEqual([]);
  });
});

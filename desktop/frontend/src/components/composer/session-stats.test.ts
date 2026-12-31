import { describe, expect, it } from "vitest";
import type { RuntimeEvent } from "../../types";
import { recentStats, userTurns } from "./session-stats";

const completion = (seq: number, data = {}): RuntimeEvent => ({
  seq, sessionId: "s", runId: "r", type: "llm.complete", at: "2026-12-31T00:00:00Z",
  data: { requestId: `q${seq}`, sessionRequests: seq + 1, elapsedMs: 2000, modelRef: "provider/a",
    usage: { requests: 0, completionTokens: 100, promptTokens: 500,
      inputUsage: { completeInputs: 1, completeOutputs: 1, cacheRead: { known: 1, tokens: 400 } },
      outputUsage: { reasoning: { known: 1, tokens: 25 } } }, ...data },
});

describe("recent session metrics", () => {
  it("uses per-answer coverage, duration-weighted throughput, and the sampled model, never the active picker", () => {
    const stats = recentStats([completion(1),
      completion(2, { elapsedMs: 3000, modelRef: "other/b" }), completion(2, { elapsedMs: 3000, modelRef: "other/b" }),
      completion(3, { discarded: "invalid" }), completion(4, { purpose: "title" }), { ...completion(5), sessionId: "peer" }], "s");
    expect(stats).toMatchObject({ model: "other/b", peak: 50, average: 40 });
    expect(stats.samples.map(s => [s.speed, s.hit, s.reasoning])).toEqual([[50, 0.8, 0.25], [100 / 3, 0.8, 0.25]]);
  });

  it("distinguishes a measured zero from a missing or invalid bucket and does not stretch the recent window", () => {
    const data = (known: number, tokens: number) => ({ usage: { promptTokens: 10, completionTokens: 0,
      inputUsage: { completeInputs: 1, completeOutputs: known, cacheRead: { known, tokens } } } });
    const stats = recentStats([...Array.from({ length: 14 }, (_, i) => completion(i, { elapsedMs: i < 3 ? 1 : 2000 })),
      completion(14, data(1, 0)), completion(15, data(0, 0)), completion(16, { ...data(1, 15), elapsedMs: 0 })], "s");
    expect(stats.peak).toBe(50);
    expect(stats.samples.slice(-3).map(s => [s.hit, s.speed])).toEqual([[0, 0], [undefined, undefined], [undefined, undefined]]);
  });

  it("drops stale samples after an unwatched request and ignores a compaction without a purpose field", () => {
    const events = [completion(1), completion(2, { sessionRequests: undefined, modelRef: "aux" })];
    expect(recentStats(events, "s", 2).model).toBe("provider/a");
    expect(recentStats(events, "s", 3)).toMatchObject({ model: undefined, samples: [], average: undefined });
  });

  it("counts user turns only in a complete, unredacted page without automatic inputs", () => {
    const first = { seq: 0, sessionId: "s", role: "user", json: {} };
    expect(userTurns([first, { ...first, seq: 1, json: { origin: "worker" } }], "s")).toBe(1);
    expect(userTurns([{ ...first, seq: 99 }], "s")).toBeUndefined();
    expect(userTurns([first, { ...first, seq: 101 }], "s")).toBeUndefined();
    expect(userTurns([{ ...first, withheld: true }], "s")).toBeUndefined();
  });
});

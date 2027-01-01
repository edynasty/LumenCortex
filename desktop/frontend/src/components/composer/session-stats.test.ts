import { describe, expect, it } from "vitest";
import type { RuntimeEvent } from "../../types";
import { recentStats, sessionLedger, userTurns } from "./session-stats";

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

  it("folds overlapping history and live receipts once, keeping the session and last 14 distinct", () => {
    const ledger = sessionLedger("s");
    const start = { ...completion(1), id: "start", type: "tool.start", data: { toolCallId: "read" } };
    const tool = { ...start, id: "t", type: "tool.end", at: "2026-12-31T00:00:00.073Z" };
    const first = completion(0, { elapsedMs: 1000 });
    ledger.append([first, start, tool, { ...tool, sessionId: "other", id: "foreign" }]);
    ledger.append([first, tool, ...Array.from({ length: 14 }, (_, i) => completion(i + 1))]);
    expect(ledger.snapshot(15)).toMatchObject({ tools: 1, toolMs: 73, steps: 15, input: 7500, cached: 6000,
      hit: 0.8, output: 1500, thought: 375, average: 1500 / 29, peak: 100, recent: { peak: 50, average: 50 } });
    expect(ledger.snapshot(16)).toMatchObject({ covered: false, cached: undefined, hit: undefined, recent: { samples: [] } });
  });

  it("uses cumulative run prices only with complete coverage and never treats absent cache reads as misses", () => {
    const ledger = sessionLedger("s");
    const spend = { unknownCostRequests: 0, estimatedCostUsd: 0, modelRequests: 1, knownCostUsd: 0.1 };
    const cost = { ...completion(0), id: "b1", type: "budget.spend", data: spend };
    ledger.append([completion(0), cost, completion(1), { ...cost, id: "b2", data: { ...spend, modelRequests: 2, knownCostUsd: 0.3 } }]);
    ledger.append([cost]);
    expect(ledger.snapshot().cost).toBe(0.3);
    ledger.append([{ ...completion(2, { usage: {} }), runId: "r2" },
      { ...cost, id: "b3", runId: "r2", data: { ...spend, unknownCostRequests: 1 } }]);
    expect(ledger.snapshot()).toMatchObject({ cost: undefined, hit: undefined, cached: undefined, thought: undefined });
  });

  it("respects reconciled totals, reporting coverage of elapsed time separately from throughput", () => {
    const ledger = sessionLedger("s");
    ledger.append([completion(0, { usage: { promptTokens: 80, completionTokens: 1, totalTokens: 140,
      inputUsage: { completeInputs: 1, completeOutputs: 1 } } })]);
    expect(ledger.snapshot()).toMatchObject({ total: 140, completeRates: true, modelMs: 2000 });
    ledger.append([completion(1, { usage: { promptTokens: 1000, inputUsage: { completeInputs: 1 } } })]);
    expect(ledger.snapshot()).toMatchObject({ total: undefined, covered: true, completeRates: false, modelMs: 4000, output: undefined, input: 1080 });
  });

  it("counts automatic recoveries even with a missing reply and measures overlapping tool calls once", () => {
    const ledger = sessionLedger("s");
    const tool = (type: string, toolCallId: string, second: number) => ({ ...completion(2),
      id: `${type}-${toolCallId}`, type, at: `2026-12-31T00:00:0${second}Z`, data: { toolCallId } });
    const retry = { ...completion(0), type: "provider.retry", id: "retry" };
    ledger.append([retry, retry, { ...retry, type: "agent.retry", id: "manual" }, completion(1),
      tool("tool.start", "a", 1), tool("tool.start", "b", 2), tool("tool.end", "a", 3), tool("tool.end", "b", 5)]);
    expect(ledger.snapshot()).toMatchObject({ covered: false, tools: 2, retries: 1, toolMs: 4000 });
    ledger.append([tool("tool.end", "orphan", 6)]);
    expect(ledger.snapshot().toolMs).toBeUndefined();
  });

  it("counts user turns only in a complete, unredacted page without automatic inputs", () => {
    const first = { seq: 0, sessionId: "s", role: "user", json: {} };
    expect(userTurns([first, { ...first, seq: 1, json: { origin: "worker" } }], "s")).toBe(1);
    expect(userTurns([{ ...first, seq: 99 }], "s")).toBeUndefined();
    expect(userTurns([first, { ...first, seq: 101 }], "s")).toBeUndefined();
    expect(userTurns([{ ...first, withheld: true }], "s")).toBeUndefined();
  });
});

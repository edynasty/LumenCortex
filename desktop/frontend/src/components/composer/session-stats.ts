import type { HostEvent, Message, RuntimeEvent } from "../../types";
import { messagePayload } from "../thread/work-log";

const field = (value: unknown) => value !== null && typeof value === "object" ? value as Record<string, unknown> : undefined;
const count = (value: unknown) => typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : undefined;
const text = (value: unknown) => typeof value === "string" && value ? value : undefined;
const RECENT = 14;
type Event = HostEvent | RuntimeEvent;

// User messages can include injected task results. A partial page is not a turn count.
export function userTurns(messages: readonly Message[], sessionId: string) {
  if (!messages.length || messages[0].seq !== 0) return;
  let turns = 0;
  for (let i = 0; i < messages.length; i++) {
    const row = messages[i];
    if (row.seq !== i || row.sessionId !== sessionId || row.withheld || row.contentOmitted) return;
    if (row.role === "user" && !messagePayload(row.json).origin) turns++;
  }
  return turns;
}

export type ReceiptPoint = {
  ordinal: number; at: string; model?: string; step?: number; ms?: number; total?: number;
  input?: number; output?: number; cached?: number; thought?: number;
  speed?: number; hit?: number; reasoning?: number;
};
export type RecentReceipts = { samples: ReceiptPoint[]; model?: string; at?: string; peak?: number; average?: number };
export type SessionReceipts = {
  recent: RecentReceipts; steps: number; tools: number; retries: number; covered: boolean; completeRates: boolean;
  total?: number; nextBoundary?: number;
  modelMs?: number; toolMs?: number; average?: number; peak?: number; cost?: number;
  input?: number; output?: number; cached?: number; thought?: number; hit?: number;
};

function sample(event: Event): ReceiptPoint | undefined {
  const data = event.data;
  // History drops purpose. Only main receipts carry the session admission counter.
  const ordinal = count(data?.sessionRequests);
  if (event.type !== "llm.complete" || !data || !ordinal || data.discarded || data.withheld ||
      (data.purpose && data.purpose !== "main")) return;
  const usage = field(data.usage);
  const coverage = field(usage?.inputUsage);
  const read = field(coverage?.cacheRead);
  const reasoning = field(field(usage?.outputUsage)?.reasoning);
  const ms = count(data.elapsedMs);
  const output = coverage?.completeOutputs === 1 ? count(usage?.completionTokens) : undefined;
  const input = coverage?.completeInputs === 1 ? count(usage?.promptTokens) : undefined;
  // A missing bucket serializes with tokens=0 and known=0. Never chart that as a miss.
  const cached = read?.known === 1 && !read.invalid ? count(read.tokens) : undefined;
  const thought = reasoning?.known === 1 && !reasoning.invalid ? count(reasoning.tokens) : undefined;
  return {
    ordinal, ms, input, output, step: count(data.step), at: event.at, model: text(data.modelRef) ?? text(data.model),
    total: (input != null && output != null) || coverage?.reportedTotals === 1 ? count(usage?.totalTokens) : undefined,
    cached: input != null && cached != null && cached <= input ? cached : undefined,
    thought: output != null && thought != null && thought <= output ? thought : undefined,
    speed: ms && output != null ? output * 1000 / ms : undefined,
    hit: input && cached != null && cached <= input ? cached / input : undefined,
    reasoning: output && thought != null && thought <= output ? thought / output : undefined,
  };
}

function recent(samples: ReceiptPoint[], requests = 0): RecentReceipts {
  // A newer Host tally invalidates a tail from before the session was unwatched.
  if ((samples.at(-1)?.ordinal ?? 0) < requests) samples = [];
  const last = samples.at(-1);
  let measuredMs = 0, output = 0, peak: number | undefined;
  for (const point of samples) {
    if (point.speed == null) continue;
    measuredMs += point.ms!;
    output += point.output!;
    peak = Math.max(peak ?? 0, point.speed);
  }
  return { samples, model: last?.model, at: last?.at, peak, average: measuredMs ? output * 1000 / measuredMs : undefined };
}

/** The live window remains usable while a history read is in flight. */
export function recentStats(events: readonly RuntimeEvent[], sessionId: string, requests?: number) {
  const samples: ReceiptPoint[] = [];
  for (let i = events.length - 1; i >= 0 && samples.length < RECENT; i--) {
    const event = events[i];
    if (event.sessionId !== sessionId) continue;
    const point = sample(event);
    if (point && (!samples.length || point.ordinal < samples.at(-1)!.ordinal)) samples.push(point);
  }
  return recent(samples.reverse(), requests);
}

/** Fold paged history and overlapping live deliveries without retaining event bodies. */
export function sessionLedger(sessionId: string) {
  const tail: ReceiptPoint[] = [];
  const seen = new Set<string>();
  const costs = new Map<string, { requests: number; usd: number | undefined }>();
  const calls = new Set<string>();
  let lastStart = 0, toolMs = 0, toolTimesKnown = true, tools = 0, retries = 0;
  let steps = 0, timed = 0, modelMs = 0, speedMs = 0, rates = 0, timedOutput = 0, peak: number | undefined;
  let total = 0, totals = 0, nextBoundary: number | undefined;
  let input = 0, output = 0, cached = 0, thought = 0, inputs = 0, outputs = 0, reads = 0, thoughts = 0;

  function append(events: readonly Event[]) {
    for (const event of events) {
      if (event.sessionId !== sessionId) continue;
      if (event.type !== "llm.complete") {
        if (!event.id || seen.has(event.id)) continue;
        if (event.type === "provider.retry") {
          seen.add(event.id);
          retries++;
        } else if (event.type === "budget.spend" && event.runId) {
          // The durable projection keeps spend on budget.spend, not inside llm.complete.
          seen.add(event.id);
          const data = event.data;
          const requests = count(data?.modelRequests);
          const usd = data?.knownCostUsd;
          if (data && requests) costs.set(event.runId, { requests, usd: typeof usd === "number" && Number.isFinite(usd) && usd >= 0 &&
            data.unknownCostRequests === 0 && data.estimatedCostUsd === 0 && !data.uncertainUsageRequests ? usd : undefined });
        } else if (event.type === "tool.start" || event.type === "tool.end") {
          seen.add(event.id);
          const id = text(event.data?.toolCallId);
          const key = event.runId && id ? `${event.runId}:${id}` : undefined;
          const at = Date.parse(event.at);
          // Count wall time only once while concurrent tool calls overlap.
          if (event.type === "tool.start") {
            tools++;
            if (!calls.size) lastStart = at;
            if (key) calls.add(key);
            else toolTimesKnown = false;
          } else if (!key || !calls.delete(key)) {
            tools++;
            toolTimesKnown = false;
          } else if (!calls.size) {
            if (at >= lastStart) toolMs += at - lastStart;
            else toolTimesKnown = false;
          }
        }
        if (nextBoundary == null && tail.length && (event.type === "checkpoint.saved" || event.type === "tool.start" ||
            event.type === "llm.request" || event.type === "run.stopped")) {
          const at = Date.parse(event.at);
          if (at >= Date.parse(tail.at(-1)!.at)) nextBoundary = at;
        }
        continue;
      }
      const point = sample(event);
      if (!point || point.ordinal <= (tail.at(-1)?.ordinal ?? 0)) continue;
      tail.push(point);
      if (tail.length > RECENT) tail.shift();
      steps++;
      nextBoundary = undefined;
      if (point.total != null) { total += point.total; totals++; }
      if (point.ms != null) { modelMs += point.ms; timed++; }
      if (point.input != null) { input += point.input; inputs++; }
      if (point.output != null) { output += point.output; outputs++; }
      if (point.cached != null) { cached += point.cached; reads++; }
      if (point.thought != null) { thought += point.thought; thoughts++; }
      if (point.speed != null) {
        rates++;
        timedOutput += point.output!;
        speedMs += point.ms!;
        peak = Math.max(peak ?? 0, point.speed);
      }
    }
  }

  function snapshot(requests = 0): SessionReceipts {
    const latest = tail.at(-1)?.ordinal ?? 0;
    const covered = steps > 0 && steps === latest && latest >= requests;
    let priced = 0, cost = 0;
    for (const entry of costs.values()) {
      if (entry.usd == null) continue;
      priced += entry.requests;
      cost += entry.usd;
    }
    return {
      recent: recent(tail.slice(), requests), steps, tools, retries, covered, nextBoundary,
      total: covered && totals === steps ? total : undefined,
      toolMs: toolTimesKnown && tools > 0 && !calls.size ? toolMs : undefined,
      modelMs: covered && timed === steps ? modelMs : undefined,
      completeRates: covered && rates === steps,
      average: speedMs ? timedOutput * 1000 / speedMs : undefined, peak,
      cost: covered && priced === latest ? cost : undefined,
      input: covered && inputs === steps ? input : undefined,
      output: covered && outputs === steps ? output : undefined,
      cached: covered && reads === steps ? cached : undefined,
      thought: covered && thoughts === steps ? thought : undefined,
      hit: covered && reads === steps && input ? cached / input : undefined,
    };
  }
  return { append, snapshot };
}

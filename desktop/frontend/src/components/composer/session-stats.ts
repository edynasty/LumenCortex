import type { Message, RuntimeEvent } from "../../types";
import { messagePayload } from "../thread/work-log";

const field = (value: unknown) => value !== null && typeof value === "object" ? value as Record<string, unknown> : undefined;
const count = (value: unknown) => typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : undefined;
const text = (value: unknown) => typeof value === "string" && value ? value : undefined;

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

function sample(data: Record<string, unknown>) {
  const usage = field(data.usage);
  const coverage = field(usage?.inputUsage);
  const read = field(coverage?.cacheRead);
  const reasoning = field(field(usage?.outputUsage)?.reasoning);
  const ms = count(data.elapsedMs);
  const output = count(usage?.completionTokens);
  const input = count(usage?.promptTokens);
  const cached = count(read?.tokens);
  const thought = count(reasoning?.tokens);
  // A missing bucket serializes with tokens=0 and known=0. Never chart that as a miss.
  // Admission increments the session's requests, not the per-response usage in llm.complete.
  const measured = coverage?.completeOutputs === 1 ? output : undefined;
  return {
    ms,
    output: measured,
    speed: ms && measured != null ? measured * 1000 / ms : undefined,
    hit: input && coverage?.completeInputs === 1 && read?.known === 1 && !read.invalid && cached != null && cached <= input
      ? cached / input : undefined,
    reasoning: measured && reasoning?.known === 1 && !reasoning.invalid && thought != null && thought <= measured
      ? thought / measured : undefined,
  };
}

/** A bounded live window, not a substitute for the Host's session totals. */
export function recentStats(events: readonly RuntimeEvent[], sessionId: string, requests?: number) {
  const samples: ReturnType<typeof sample>[] = [];
  const seen = new Set<string>();
  let latest: RuntimeEvent | undefined;
  let measuredMs = 0, output = 0, peak: number | undefined;
  for (let i = events.length - 1; i >= 0; i--) {
    const event = events[i];
    const data = event.data;
    if (event.sessionId !== sessionId || event.type !== "llm.complete" || !data || data.discarded || data.withheld) continue;
    // History drops purpose. Only main responses carry the cumulative admission counter;
    // a compaction is also llm.complete but has no counter. The watcher starts at the
    // history tail on re-entry, so a newer Host tally invalidates our old observations.
    const ordinal = count(data.sessionRequests);
    if (!ordinal || (data.purpose && data.purpose !== "main")) continue;
    if (!latest && requests != null && ordinal < requests) break;
    const id = text(data.requestId) ?? event.id;
    if (id && seen.has(id)) continue;
    if (id) seen.add(id);
    latest ??= event;
    const point = sample(data);
    samples.push(point);
    if (point.speed != null) {
      measuredMs += point.ms!;
      output += point.output!;
      peak = Math.max(peak ?? 0, point.speed);
    }
    if (samples.length === 14) break;
  }
  const model = text(latest?.data?.modelRef) ?? text(latest?.data?.model);
  return { samples: samples.reverse(), model, at: latest?.at, peak, average: measuredMs ? output * 1000 / measuredMs : undefined };
}

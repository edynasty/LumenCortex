import { describe, expect, it } from "vitest";
import { boundedEvents } from "./useExecutionInspector";
import type { RuntimeEvent } from "../../types";

describe("Inspector event window", () => {
  it("deduplicates live delivery and restored history by durable id", () => {
    const event: RuntimeEvent = { id: "same", seq: 7, cursor: 42, at: "2026-11-08T00:00:00Z", type: "tool.end", data: { ok: true } };
    const result = boundedEvents([event], [{ ...event, seq: 0 }]);
    expect(result.events).toEqual([{ ...event, seq: 0 }]);
  });
  it("retains the newest cursor window within record and UTF-8 byte limits", () => {
    const rows: RuntimeEvent[] = Array.from({ length: 600 }, (_, i) => ({ id: String(i), cursor: i + 1, seq: i, at: "2026-11-08T00:00:00Z", type: "tool.end", data: { content: "界".repeat(2000) } }));
    const result = boundedEvents([], rows);
    expect(result.trimmed).toBe(true);
    expect(result.events.at(-1)?.id).toBe("599");
    expect(result.events.length).toBeLessThanOrEqual(500);
    expect(result.events.reduce((n, row) => n + new TextEncoder().encode(JSON.stringify(row)).length, 0)).toBeLessThanOrEqual(2 * 1024 * 1024);
  });
});

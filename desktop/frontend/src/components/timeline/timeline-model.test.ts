import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent } from "../../types";
import { describeRow, groupHeader, hubState } from "./timeline-copy";
import { compareEvents, matchesFilter, timelineGroups, timelineRows } from "./timeline-model";

const labels = copy.en;
const timelineCss = readFileSync(resolve(process.cwd(), "src/components/timeline/timeline.css"), "utf8");

let next = 0;
function ev(type: string, patch: Partial<RuntimeEvent> = {}, data: Record<string, unknown> = {}): RuntimeEvent {
  next += 1;
  return { id: `e${next}`, seq: next, cursor: next, sessionId: "s1", runId: "r1", at: `2026-11-28T10:00:${String(next).padStart(2, "0")}Z`, type, data, ...patch };
}

describe("timelineRows", () => {
  it("pairs a tool call's start and end into one row at the start, with the span and the end's outcome", () => {
    // A live start may carry the arguments; Core does not store them, so the row never shows them.
    const start = ev("tool.start", { at: "2026-11-28T10:00:00Z" }, { toolCallId: "c1", name: "bash", step: 3, args: { command: "go test ./..." } });
    const end = ev("tool.end", { at: "2026-11-28T10:00:02.500Z" }, { toolCallId: "c1", name: "bash", ok: false, step: 3 });
    const rows = timelineRows([end, start]);
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ key: start.id, event: end, start, outcome: "failed", problem: true, durationMs: 2500 });
    expect(describeRow(rows[0], labels)).toEqual({ title: "bash", detail: "step 3", end: "2.5 s · Failed", icon: "tool", tone: "bad" });
  });

  it("keeps the row's key when the end arrives, so the selection stays on it", () => {
    const start = ev("tool.start", {}, { toolCallId: "c2", name: "read" });
    const running = timelineRows([start]);
    expect(running[0]).toMatchObject({ key: start.id, outcome: "running", problem: false });
    const done = timelineRows([start, ev("tool.end", {}, { toolCallId: "c2", ok: true })]);
    expect(done[0].key).toBe(running[0].key);
    expect(done[0].outcome).toBe("ok");
  });

  it("pairs by the correlation id when the payload has no tool call id, and leaves an end without a start alone", () => {
    const start = ev("tool.start", { correlationId: "k1" }, { name: "edit" });
    const end = ev("tool.end", { correlationId: "k1" }, { denied: true });
    const orphan = ev("tool.end", { correlationId: "gone" }, { name: "bash", ok: true });
    const rows = timelineRows([start, end, orphan]);
    expect(rows.map((row) => row.outcome)).toEqual(["denied", "ok"]);
    expect(rows[1].durationMs).toBeUndefined();
    expect(describeRow(rows[0], labels).end).toContain(labels.tlDenied);
  });

  it("does not pair a start with no id to an end with no id", () => {
    const rows = timelineRows([ev("tool.start", {}, { name: "bash" }), ev("tool.end", {}, { name: "bash", ok: true })]);
    expect(rows.map((row) => row.outcome)).toEqual(["running", "ok"]);
  });

  it("leaves live output out and orders by Core's cursor", () => {
    const late = ev("llm.request", { cursor: 9 });
    const early = ev("run.started", { cursor: 2 });
    const rows = timelineRows([late, ev("tool.output", { cursor: 5 }), ev("llm.delta", { cursor: 6 }), early]);
    expect(rows.map((row) => row.event.type)).toEqual(["run.started", "llm.request"]);
  });

  it("orders events without a cursor by their instant, whatever the length of Core's fraction of a second", () => {
    // Go writes RFC 3339 with trailing zeros of the fraction removed: .1 is earlier than .12, and a whole
    // second earlier than any fraction of it.
    const tenth = ev("edit.committed", { cursor: undefined, seq: 1, at: "2026-11-28T10:00:05.1Z" });
    const twelfth = ev("edit.committed", { cursor: undefined, seq: 2, at: "2026-11-28T10:00:05.12Z" });
    const whole = ev("edit.committed", { cursor: undefined, seq: 3, at: "2026-11-28T10:00:05Z" });
    const later = ev("edit.committed", { cursor: undefined, seq: 4, at: "2026-11-28T10:00:05.300000001Z" });
    expect([later, twelfth, tenth, whole].sort(compareEvents).map((event) => event.at)).toEqual([whole.at, tenth.at, twelfth.at, later.at]);
    expect(compareEvents(tenth, twelfth)).toBeLessThan(0);
  });

  it("leaves Core's live relay of a sub-agent's events out of the parent's rows", () => {
    const rows = timelineRows([ev("run.started"), ev("subagent.event", { cursor: undefined }, { childSessionId: "c1", eventType: "llm.request" })]);
    expect(rows.map((row) => row.event.type)).toEqual(["run.started"]);
  });

  it("flags failures, refusals, failover and an interrupted turn as problems, by type, never by error text", () => {
    const rows = timelineRows([
      ev("llm.complete", {}, { elapsedMs: 1200 }),
      ev("provider.failover", {}, { modelRef: "a/x", nextModelRef: "b/y" }),
      ev("subagent.start_failed", {}, { error: "no slot" }),
      ev("hub.command.rejected", {}, { verb: "pause" }),
      // A live run.stopped carries the error; the stored one is empty, so the row is the same either way.
      ev("run.stopped", {}, { error: "boom" }),
      ev("worktree.created", {}, { branch: "lc/s1", path: "/w" }),
      ev("session.interrupted", {}, { kind: "cancelled", error: "context canceled" }),
    ]);
    expect(rows.map((row) => row.problem)).toEqual([false, true, true, true, false, false, true]);
    expect(rows[0].durationMs).toBe(1200);
    expect(describeRow(rows[1], labels)).toMatchObject({ end: labels.tlSwitched, detail: "a/x · → b/y" });
    expect(describeRow(rows[4], labels)).toMatchObject({ title: labels.tlRunStopped, detail: "", end: "" });
    // Core's lifecycle types have words, not their type names (DESIGN §14.5).
    expect(describeRow(rows[5], labels)).toMatchObject({ title: labels.tlWorktreeCreated, detail: "" });
    expect(describeRow(rows[6], labels)).toMatchObject({ title: labels.tlTurnInterrupted, end: labels.tlInterrupted, detail: "cancelled" });
    expect(rows.filter((row) => matchesFilter(row, "problems"))).toHaveLength(4);
    expect(rows.filter((row) => matchesFilter(row, "model"))).toHaveLength(2);
  });

  it("writes the run's usage with Core's estimate marked and kept apart from known tokens", () => {
    const [known, both, estimated] = timelineRows([
      ev("budget.spend", {}, { knownTokens: 12400, estimatedTokens: 0, modelRequests: 2 }),
      ev("budget.spend", {}, { knownTokens: 12400, estimatedTokens: 300, modelRequests: 3 }),
      ev("budget.spend", {}, { knownTokens: 0, estimatedTokens: 300, modelRequests: 4 }),
    ]);
    expect(describeRow(known, labels).detail).toBe("12,400 tokens · 2 requests");
    expect(describeRow(both, labels).detail).toBe("12,400 + ≈300 tokens · 3 requests");
    expect(describeRow(estimated, labels).detail).toBe("≈300 tokens · 4 requests");
    expect(known.category).toBe("model");
  });

  it("writes a type this build does not describe as Core's type name", () => {
    const [row] = timelineRows([ev("schedule.fired", {}, { name: "nightly" })]);
    expect(describeRow(row, labels)).toMatchObject({ title: "schedule.fired", detail: "nightly", end: "" });
  });
});

describe("timelineGroups", () => {
  it("groups by run, ends a group at its stop, and gives events outside a run their own group", () => {
    const rows = timelineRows([
      ev("run.started", { runId: "r1", at: "2026-11-28T10:00:00Z" }),
      ev("llm.request", { runId: "r1" }),
      ev("run.stopped", { runId: "r1", at: "2026-11-28T10:00:42Z" }),
      ev("worktree.created", { runId: undefined }),
      ev("run.started", { runId: "r2" }),
      ev("llm.request", { runId: "r2" }),
    ]);
    const groups = timelineGroups(rows);
    expect(groups.map((group) => [group.runId, group.rows.length, group.stopped])).toEqual([["r1", 3, true], ["", 1, true], ["r2", 2, false]]);
    expect(groupHeader(groups[0], labels).state).toBe(`${labels.tlRunEnded} · 42 s`);
    expect(groupHeader(groups[1], labels)).toEqual({ title: labels.tlOutsideRun, state: "" });
    expect(groupHeader(groups[2], labels).state).toBe(labels.tlInProgress);
  });

  it("puts a turn's session.start, which Core sends before the run has an id, in the run it opens", () => {
    const groups = timelineGroups(timelineRows([
      ev("session.start", { runId: undefined }),
      ev("run.started", { runId: "r1" }),
      ev("run.stopped", { runId: "r1" }),
      ev("session.start", { runId: undefined }),
      ev("worktree.created", { runId: undefined }),
    ]));
    expect(groups.map((group) => [group.runId, group.rows.map((row) => row.event.type)])).toEqual([
      ["r1", ["session.start", "run.started", "run.stopped"]],
      // Not followed by its run: it stays outside.
      ["", ["session.start", "worktree.created"]],
    ]);
  });

  it("says how a run ended by its terminal event's type", () => {
    const failed = timelineGroups(timelineRows([ev("run.started", { runId: "f" }), ev("session.failed", { runId: "f" }), ev("run.stopped", { runId: "f" })]));
    expect(groupHeader(failed[0], labels)).toMatchObject({ tone: "bad" });
    expect(groupHeader(failed[0], labels).state.startsWith(labels.tlRunEndedError)).toBe(true);
    const interrupted = timelineGroups(timelineRows([ev("run.started", { runId: "i" }), ev("session.interrupted", { runId: "i" }), ev("run.stopped", { runId: "i" })]));
    expect(groupHeader(interrupted[0], labels)).toMatchObject({ tone: "warn" });
    expect(groupHeader(interrupted[0], labels).state.startsWith(labels.tlInterrupted)).toBe(true);
    // The colour repeats the word (DESIGN §14.4: "出错结束" --bad, "中断" --warn): each tone has its rule.
    for (const tone of [groupHeader(failed[0], labels).tone, groupHeader(interrupted[0], labels).tone]) {
      expect(timelineCss).toMatch(new RegExp(`\\.tl-group-state\\.is-${tone}\\s*\\{[^}]*color:\\s*var\\(--${tone}\\)`));
    }
    // A live run.stopped's error text alone does not make the run "ended with an error".
    const live = timelineGroups(timelineRows([ev("run.started", { runId: "l" }), ev("session.complete", { runId: "l" }), ev("run.stopped", { runId: "l" }, { error: "boom" })]));
    expect(groupHeader(live[0], labels)).not.toHaveProperty("tone");
  });
});

describe("hubState", () => {
  it("has a word for every Hub agent state in the design table, in both locales", () => {
    const states = ["running", "pause_requested", "paused", "cancelling", "waiting_gate", "completed", "failed", "interrupted", "idle"];
    for (const locale of [copy.en, copy["zh-CN"]]) {
      const words = states.map((state) => hubState(state, locale).word);
      expect(new Set(words).size).toBe(states.length);
      expect(words.every((word) => word && !states.includes(word))).toBe(true);
    }
    // Core's state for a paused run whose process ended (runtime HubStateInterruptedStop): the table's "Paused".
    for (const locale of [copy.en, copy["zh-CN"]]) {
      expect(hubState("interrupted(paused)", locale)).toMatchObject({ word: locale.tlHubPaused, icon: "paused" });
    }
    expect(hubState("running", labels).icon).toBe("ring");
    expect(hubState("something_new", labels).word).toBe("something_new");
  });
});

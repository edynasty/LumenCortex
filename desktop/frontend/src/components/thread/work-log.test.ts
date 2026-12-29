import { describe, expect, it } from "vitest";
import type { Message } from "../../types";
import { groupEntries, turnItems } from "./thread-entries";
import { changedFiles, summarize, type WorkItem } from "./work-log";

const row = (seq: number, role: string, json: Record<string, unknown>): Message => ({ sessionId: "s", seq, role, json });
const calls = (seq: number, ...made: [id: string, name: string, target: string][]) => row(seq, "assistant", {
  content: "", tool_calls: made.map(([id, name, target]) => ({ id, function: { name }, target })),
});
const result = (seq: number, id: string, json: Record<string, unknown> = {}) => row(seq, "tool", { tool_call_id: id, name: "", content: "", outcome: "ok", ...json });
const states = (items: readonly WorkItem[]) => items.map((item) => (item.kind === "call" ? `${item.target}:${item.state}` : item.kind));

describe("groupEntries", () => {
  it("makes one log of the calls between two messages and pairs results that arrive out of order", () => {
    const entries = groupEntries([
      row(0, "user", { content: "go" }), calls(1, ["a", "read_file", "a.go"], ["b", "read_file", "b.go"]),
      result(2, "b", { outcome: "failed" }), result(3, "a"), calls(4, ["c", "shell", "go test"]), result(5, "c"), row(6, "assistant", { content: "Done." }),
    ], false);
    expect(entries.map((entry) => entry.kind)).toEqual(["message", "work", "message"]);
    expect(states(turnItems(entries))).toEqual(["a.go:ok", "b.go:failed", "go test:ok"]);
  });

  it("says that a call runs only while the run works, and only for the newest row", () => {
    const rows = [row(0, "user", { content: "go" }), calls(1, ["a", "read_file", "a.go"]), calls(2, ["b", "shell", "make"])];
    expect(states(turnItems(groupEntries(rows, true)))).toEqual(["a.go:none", "make:running"]);
    expect(states(turnItems(groupEntries(rows, false)))).toEqual(["a.go:none", "make:none"]);
  });

  it("does not give a reused call id the result of an earlier call", () => {
    const entries = groupEntries([calls(1, ["x", "read_file", "a.go"]), result(2, "x"), calls(3, ["x", "read_file", "b.go"])], true);
    expect(states(turnItems(entries))).toEqual(["a.go:ok", "b.go:running"]);
  });
});

describe("what a turn did", () => {
  const items = turnItems(groupEntries([
    calls(1, ["a", "read_file", "a.go"], ["b", "read_file", "a.go"]), result(2, "a", { durationMs: 3000 }), result(3, "b", { durationMs: 1000 }),
    calls(4, ["c", "edit_file", "a.go"]), result(5, "c", { outcome: "failed", durationMs: 500 }),
    calls(6, ["d", "edit_file", "a.go"]), result(7, "d", { durationMs: 500 }),
  ], false));

  it("counts a file once, names failures and does not add up calls that ran side by side", () => {
    expect(summarize(items)).toEqual({ did: [{ kind: "read", count: 1 }, { kind: "edit", count: 1 }], failed: 1, ms: 4000 });
  });

  it("counts only files whose change succeeded", () => {
    expect(changedFiles(items)).toBe(1);
    expect(changedFiles(items.slice(0, 3))).toBe(0);
  });
});

import { describe, expect, it } from "vitest";
import type { HubView } from "./hub-types";
import { checkTally, currentTool, shortCount, usageFromEvents, usageFromHub } from "./thread-signals";
import type { ChecksInfo, RuntimeEvent } from "../types";

let seq = 0;
const event = (type: string, data: Record<string, unknown> = {}, sessionId = "s1"): RuntimeEvent => ({ seq: (seq += 1), at: "", type, sessionId, data });

describe("currentTool", () => {
  it("names the tool of the newest start the session has not ended", () => {
    const events = [event("tool.start", { toolCallId: "a", name: "read_file", step: 1 }), event("tool.end", { toolCallId: "a" }), event("tool.start", { toolCallId: "b", name: "edit_file", step: 2 })];
    expect(currentTool(events, "s1")).toEqual({ name: "edit_file", step: 2 });
  });

  it("names nothing once the newest call ended, the run stopped, or the events are another session's", () => {
    expect(currentTool([event("tool.start", { toolCallId: "a", name: "shell" }), event("tool.end", { toolCallId: "a" })], "s1")).toBeUndefined();
    expect(currentTool([event("tool.start", { toolCallId: "a", name: "shell" }), event("run.stopped")], "s1")).toBeUndefined();
    expect(currentTool([event("tool.start", { toolCallId: "a", name: "shell" }, "child")], "s1")).toBeUndefined();
  });

  it("leaves the step out when Core did not report one, and never guesses a name", () => {
    expect(currentTool([event("tool.start", { toolCallId: "a", name: "shell" })], "s1")).toEqual({ name: "shell" });
    expect(currentTool([event("tool.start", { toolCallId: "a" })], "s1")).toBeUndefined();
  });
});

describe("checkTally", () => {
  const check = (id: string, required: boolean, satisfied: boolean) => ({ spec: { id, kind: "test", timeout: 0, required, source: "workspace" }, satisfied });
  it("counts required checks only, and none when there is none", () => {
    const info = { sessionId: "s1", env: { head: "", dirtyHash: "" }, checks: [check("a", true, true), check("b", true, false), check("c", false, true)] } satisfies ChecksInfo;
    expect(checkTally(info)).toEqual({ satisfied: 1, required: 2 });
    expect(checkTally({ ...info, checks: [check("c", false, true)] })).toBeUndefined();
    expect(checkTally({ ...info, checks: null })).toBeUndefined();
    expect(checkTally(undefined)).toBeUndefined();
  });
});

describe("usage", () => {
  it("takes Core's newest running total for the session and keeps the estimate apart", () => {
    const events = [
      event("budget.spend", { modelRequests: 2, knownTokens: 900 }),
      event("budget.spend", { modelRequests: 5, knownTokens: 18_200, estimatedTokens: 300 }),
      event("budget.spend", { modelRequests: 9, knownTokens: 99_000 }, "other"),
    ];
    expect(usageFromEvents(events, "s1")).toEqual({ requests: 5, tokens: 18_200, estimatedTokens: 300 });
    expect(usageFromEvents([], "s1")).toBeUndefined();
    expect(usageFromEvents([...events, event("run.started")], "s1")).toBeUndefined();
    expect(currentTool([event("tool.start", { name: "read_thread" }), event("run.started")], "s1")).toBeUndefined();
  });

  it("reads the session's own spend from the Hub view, and nothing for an empty one", () => {
    const view = {
      root: "s1", generatedAt: "", eventCursor: { state: "withheld" }, tasks: [],
      agents: [
        { sessionId: "s1", role: "root", state: "idle", live: false, boundary: { event: "" }, revision: 1, spend: { requests: 4, promptTokens: 10, completionTokens: 5, totalTokens: 15, costKnown: false } },
        { sessionId: "s2", role: "worker", state: "idle", live: false, boundary: { event: "" }, revision: 1, spend: { requests: 0, promptTokens: 0, completionTokens: 0, totalTokens: 0, costKnown: false } },
      ],
    } satisfies HubView;
    expect(usageFromHub(view, "s1")).toEqual({ requests: 4, tokens: 15, estimatedTokens: 0 });
    expect(usageFromHub(view, "s2")).toBeUndefined();
    expect(usageFromHub(undefined, "s1")).toBeUndefined();
  });

  it("shortens counts", () => {
    expect(shortCount(950)).toBe("950");
    expect(shortCount(18_240)).toBe("18.2k");
    expect(shortCount(2_000)).toBe("2k");
    expect(shortCount(1_400_000)).toBe("1.4M");
  });
});

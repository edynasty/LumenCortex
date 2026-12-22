import { beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentConfig } from "../types";
import {
  MAX_PLAN_SESSIONS,
  pausePlan,
  sameBreakpoints,
  setPauseNext,
  setPausePoints,
  startAgentRun,
  withRunDebug,
} from "./agent-pause-points";

const mocks = vi.hoisted(() => ({ startAgent: vi.fn(), continueAgent: vi.fn() }));
vi.mock("./bridge", () => ({ bridge: mocks }));

const config: AgentConfig = { policy: "workspace", maxSteps: 40, maxToolCallsPerStep: 8, delegation: "none" };

beforeEach(() => {
  localStorage.clear();
  mocks.startAgent.mockReset();
  mocks.continueAgent.mockReset();
});

describe("agent pause points", () => {
  it("keeps only rows Core would accept from what is stored", () => {
    localStorage.setItem("lcx-agent-debug", JSON.stringify({
      s1: {
        points: [
          { id: "a", event: "BeforeToolCall", tool: "bash", enabled: true },
          { id: "a", event: "AfterToolCall", enabled: true },
          { id: "b", event: "NoSuchEvent", enabled: true },
          { id: "c", event: "AfterModelCall", tool: "bash", enabled: false },
          "junk",
        ],
        usedAt: 1,
      },
      s2: "junk",
    }));
    expect(pausePlan("s1").points).toEqual([
      { id: "a", event: "BeforeToolCall", tool: "bash", enabled: true },
      // A tool only narrows the boundaries that name one.
      { id: "c", event: "AfterModelCall", enabled: false },
    ]);
    expect(pausePlan("s2")).toEqual({ points: [], pauseNext: false });
  });

  it("leaves a run's config alone when the session has no plan, and carries every point otherwise", () => {
    expect(withRunDebug("s1", config)).toBe(config);
    setPausePoints("s1", [
      { id: "a", event: "BeforeToolCall", tool: "read_file", enabled: true },
      { id: "b", event: "BeforeDelivery", enabled: false },
    ]);
    setPauseNext("s1", true);
    expect(withRunDebug("s1", config).debug).toEqual({
      pauseOnStart: true,
      breakpoints: [
        { id: "a", event: "BeforeToolCall", tool: "read_file", enabled: true },
        { id: "b", event: "BeforeDelivery", enabled: false },
      ],
    });
    expect(withRunDebug("s2", config)).toBe(config);
  });

  it("turns pause-at-start off once a run took it, and keeps it when the start failed", async () => {
    setPauseNext("s1", true);
    mocks.startAgent.mockRejectedValueOnce(new Error("runtime unavailable"));
    await expect(startAgentRun("s1", config)).rejects.toThrow("runtime unavailable");
    expect(pausePlan("s1").pauseNext).toBe(true);

    mocks.startAgent.mockResolvedValueOnce({ id: "s1" });
    await startAgentRun("s1", config);
    expect(mocks.startAgent).toHaveBeenLastCalledWith("s1", expect.objectContaining({ debug: { pauseOnStart: true } }));
    expect(pausePlan("s1").pauseNext).toBe(false);
  });

  it("remembers at most the most recently used sessions", () => {
    const now = vi.spyOn(Date, "now");
    for (let i = 0; i <= MAX_PLAN_SESSIONS; i++) {
      now.mockReturnValue(1000 + i);
      setPauseNext(`s${i}`, true);
    }
    now.mockRestore();
    expect(pausePlan("s0").pauseNext).toBe(false);
    expect(pausePlan("s1").pauseNext).toBe(true);
    expect(pausePlan(`s${MAX_PLAN_SESSIONS}`).pauseNext).toBe(true);
  });

  it("compares where the run stops with the saved plan: enabled points only, in any order, not past fields Desktop never sets", () => {
    const points = [
      { id: "a", event: "BeforeToolCall" as const, tool: "bash", enabled: true },
      { id: "b", event: "AfterModelCall" as const, enabled: false },
    ];
    expect(sameBreakpoints(points, [
      { id: "b", event: "AfterModelCall", enabled: false },
      { id: "a", event: "BeforeToolCall", tool: "bash", enabled: true },
    ])).toBe(true);
    expect(sameBreakpoints(points, [
      { id: "b", event: "AfterModelCall", enabled: true },
      { id: "a", event: "BeforeToolCall", tool: "bash", enabled: true },
    ])).toBe(false);
    expect(sameBreakpoints(points, [
      { id: "b", event: "AfterModelCall", enabled: false },
      { id: "a", event: "BeforeToolCall", tool: "bash", enabled: true, once: true },
    ])).toBe(false);
    expect(sameBreakpoints(points, [])).toBe(false);
    // A disabled point stops nothing: saved but absent from the run, the two still stop at the same places.
    expect(sameBreakpoints(points, [{ id: "a", event: "BeforeToolCall", tool: "bash", enabled: true }])).toBe(true);
  });
});

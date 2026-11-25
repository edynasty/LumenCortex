import { describe, expect, it } from "vitest";
import { agentPulseItems, summarizePulse, type PulseItem } from "./focus-pulse";

const item = (id: string, kind: PulseItem["kind"], mode: PulseItem["mode"] = "agents"): PulseItem => ({ id, kind, mode, title: id });

describe("summarizePulse", () => {
  it("is null when nothing in that mode is waiting", () => {
    expect(summarizePulse([], "agents")).toBeNull();
    expect(summarizePulse([item("d1", "breakpoint", "ide")], "agents")).toBeNull();
  });

  it("counts every kind and puts the most urgent first, keeping the sources' order within a kind", () => {
    const pulse = summarizePulse([item("a", "blocked"), item("b", "failed"), item("c", "approval"), item("d", "failed")], "agents");
    expect(pulse?.total).toBe(4);
    expect(pulse?.top).toBe("approval");
    expect(pulse?.counts).toEqual({ approval: 1, failed: 2, blocked: 1, breakpoint: 0, ready: 0 });
    expect(pulse?.items.map((entry) => entry.id)).toEqual(["c", "b", "d", "a"]);
  });

  it("changes its signature when the waiting set changes, not when the sources reorder it", () => {
    const one = summarizePulse([item("a", "failed"), item("b", "approval")], "agents");
    const reordered = summarizePulse([item("b", "approval"), item("a", "failed")], "agents");
    const changedKind = summarizePulse([item("a", "blocked"), item("b", "approval")], "agents");
    expect(reordered?.signature).toBe(one?.signature);
    expect(changedKind?.signature).not.toBe(one?.signature);
  });
});

describe("agentPulseItems", () => {
  it("maps gate, failure and interruption to approval, failed and blocked; running and finished threads wait for no one", () => {
    const items = agentPulseItems([
      { id: "gate", title: "Gate", status: "waiting_gate", active: false },
      { id: "fail", title: "Fail", status: "failed", active: false },
      { id: "stop", title: "Stop", status: "interrupted", active: false },
      { id: "done", title: "Done", status: "completed", active: false },
      { id: "live", title: "Live", status: "waiting_gate", active: true },
    ]);
    expect(items).toEqual([
      { id: "gate", kind: "approval", mode: "agents", title: "Gate" },
      { id: "fail", kind: "failed", mode: "agents", title: "Fail" },
      { id: "stop", kind: "blocked", mode: "agents", title: "Stop" },
    ]);
  });
});

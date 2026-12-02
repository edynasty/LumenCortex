import { beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkflowGateSummary, WorkflowSummary } from "../types";

const mocks = vi.hoisted(() => ({ approveWorkflowGate: vi.fn(), startAgent: vi.fn() }));
vi.mock("./bridge", () => ({ bridge: mocks }));

import { approveGateAndContinue, pendingHumanGates } from "./workflow-gate";

const gate = (id: string, type = "human"): WorkflowGateSummary => ({ id, type, title: id, description: "" });
const summary = (pendingGates: WorkflowGateSummary[]): WorkflowSummary => ({
  id: "wf", title: "wf", currentAction: "", currentTitle: "", terminal: false, status: "waiting_gate", canFinish: false, pendingGates, revision: "tv1",
});

describe("approveGateAndContinue", () => {
  beforeEach(() => vi.clearAllMocks());

  it("starts the run only when Core reports no human gate left; a condition gate is Core's to settle", async () => {
    mocks.approveWorkflowGate.mockResolvedValue(summary([gate("auto", "condition")]));
    const config = vi.fn(() => ({ maxSteps: 4 }));
    const shown = summary([gate("g1")]);
    const result = await approveGateAndContinue("s1", shown, "g1", config);
    expect(mocks.approveWorkflowGate).toHaveBeenCalledWith("s1", "g1", shown);
    expect(result.started).toBe(true);
    expect(mocks.startAgent).toHaveBeenCalledWith("s1", { maxSteps: 4 });
  });

  it("does not start, nor read the settings, while another human gate waits", async () => {
    mocks.approveWorkflowGate.mockResolvedValue(summary([gate("g2")]));
    const config = vi.fn();
    const onApproved = vi.fn();
    const result = await approveGateAndContinue("s1", summary([gate("g1"), gate("g2")]), "g1", config, onApproved);
    expect(result.started).toBe(false);
    expect(onApproved).toHaveBeenCalledWith(summary([gate("g2")]));
    expect(config).not.toHaveBeenCalled();
    expect(mocks.startAgent).not.toHaveBeenCalled();
  });

  it("starts nothing when the approval fails", async () => {
    mocks.approveWorkflowGate.mockRejectedValue(new Error("gate not pending"));
    await expect(approveGateAndContinue("s1", summary([gate("g1")]), "g1", () => ({}))).rejects.toThrow("gate not pending");
    expect(mocks.startAgent).not.toHaveBeenCalled();
  });

  it("lists only human gates, in Core's order", () => {
    expect(pendingHumanGates(summary([gate("b"), gate("c", "condition"), gate("a")])).map((item) => item.id)).toEqual(["b", "a"]);
    expect(pendingHumanGates(null)).toEqual([]);
  });
});

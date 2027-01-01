import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent } from "../../types";
import { UnknownStatus, WhisperChip } from "./ThreadSignals";

const bridge = vi.hoisted(() => ({
  sessionChecks: vi.fn(),
  hubView: vi.fn(),
  startHubEvents: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge }));

import { useThreadSignals } from "./useThreadSignals";

const labels = copy.en;

describe("context whisper (CP-F08)", () => {
  it("names the most pressing kind with its count and opens that item on the Context page", () => {
    const open = vi.fn();
    render(<WhisperChip labels={labels} whisper={{ kind: "counterexample", count: 2, nodeId: "experience:b", total: 3 }} onOpen={open} />);
    const chip = screen.getByRole("button", { name: new RegExp(labels.ctxExperienceCounterexample) });
    expect(chip).toHaveTextContent(`${labels.ctxExperienceCounterexample} · 2`);
    fireEvent.click(chip);
    expect(open).toHaveBeenCalledWith("experience:b");
  });

  it("is quiet text, not a control, where no Inspector shows the thread", () => {
    render(<WhisperChip labels={labels} whisper={{ kind: "condition", count: 1, nodeId: "experience:a", total: 1 }} />);
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText(labels.ctxExperienceConditionCheck)).toBeInTheDocument();
  });
});

it("marks an unknown status read-only and offers no action (HB-UNK-01)", () => {
  render(<UnknownStatus status="paused_v2" labels={labels} />);
  expect(screen.getByRole("status")).toHaveTextContent(labels.signalUnknown);
  expect(screen.getByRole("status")).toHaveAttribute("title", expect.stringContaining("paused_v2"));
  expect(screen.queryByRole("button")).toBeNull();
});

describe("useThreadSignals", () => {
  beforeEach(() => {
    for (const fn of Object.values(bridge)) fn.mockReset();
    bridge.sessionChecks.mockResolvedValue({ sessionId: "s1", env: { head: "h", dirtyHash: "", worktreeId: "" }, checks: [{ spec: { id: "t", kind: "test", timeout: 0, required: true, source: "workspace" }, satisfied: true }] });
    bridge.hubView.mockResolvedValue({ root: "s1", generatedAt: "", cursor: 0, tasks: [], agents: [{ sessionId: "s1", runId: "run1", role: "root", state: "running", live: true, boundary: { event: "" }, revision: 1, spend: { requests: 3, promptTokens: 1, completionTokens: 1, totalTokens: 1200, costKnown: false } }] });
  });

  it("reads checks and spend when the thread opens and when its run ends, and never starts a Hub stream", async () => {
    const { result, rerender } = renderHook(({ running, events }: { running: boolean; events: RuntimeEvent[] }) => useThreadSignals("s1", running, events, running ? "run1" : undefined), { initialProps: { running: true, events: [] as RuntimeEvent[] } });
    await waitFor(() => expect(result.current.checks).toEqual({ satisfied: 1, required: 1 }));
    expect(result.current.usage).toEqual({ requests: 3, tokens: 1200, estimatedTokens: 0 });
    expect(bridge.hubView).toHaveBeenCalledTimes(1);

    // While running, the live events win over the Hub view read at open.
    const live: RuntimeEvent[] = [
      { seq: 1, at: "", type: "tool.start", sessionId: "s1", data: { toolCallId: "c", name: "shell", step: 2 } },
      { seq: 2, at: "", type: "budget.spend", sessionId: "s1", runId: "run1", data: { modelRequests: 4, knownTokens: 1500 } },
    ];
    rerender({ running: true, events: live });
    expect(result.current.tool).toEqual({ name: "shell", step: 2 });
    expect(result.current.usage?.requests).toBe(4);
    expect(bridge.hubView).toHaveBeenCalledTimes(1);

    const over: RuntimeEvent[] = [
      { seq: 1, at: "2026-09-22T01:00:00Z", type: "run.started", sessionId: "s1" }, ...live,
      { seq: 3, at: "2026-09-22T01:00:48Z", type: "run.stopped", sessionId: "s1" },
    ];
    await act(async () => rerender({ running: false, events: over }));
    expect(result.current.times.ms).toBe(48_000);
    expect(result.current.tool).toBeUndefined();
    await waitFor(() => expect(bridge.hubView).toHaveBeenCalledTimes(2));
    expect(bridge.sessionChecks).toHaveBeenCalledTimes(2);
    expect(bridge.startHubEvents).not.toHaveBeenCalled();
  });

  // DTI-R-05: a check change re-reads the same thread; its chips stay until the new answer arrives.
  it("keeps the last signals while it re-reads the same thread, and drops them for another", async () => {
    const { result, rerender } = renderHook(({ sessionId, events }: { sessionId: string; events: RuntimeEvent[] }) => useThreadSignals(sessionId, true, events, "run1"), { initialProps: { sessionId: "s1", events: [] as RuntimeEvent[] } });
    await waitFor(() => expect(result.current.checks).toEqual({ satisfied: 1, required: 1 }));
    bridge.sessionChecks.mockReturnValue(new Promise(() => undefined));
    bridge.hubView.mockReturnValue(new Promise(() => undefined));
    await act(async () => rerender({ sessionId: "s1", events: [{ seq: 5, at: "", type: "task_state.updated", sessionId: "s1" }] }));
    expect(bridge.sessionChecks).toHaveBeenCalledTimes(2);
    expect(result.current.checks).toEqual({ satisfied: 1, required: 1 });
    expect(result.current.usage?.requests).toBe(3);
    await act(async () => rerender({ sessionId: "s2", events: [] }));
    expect(result.current.checks).toBeUndefined();
    expect(result.current.usage).toBeUndefined();
  });

  it("never labels a previous run's spend as the follow-up's own", async () => {
    const events = [{ seq: 1, at: "", sessionId: "s1", type: "budget.spend", runId: "run1", data: { knownTokens: 857051 } }];
    const { result } = renderHook(() => useThreadSignals("s1", true, events, "run2"));
    await waitFor(() => expect(result.current.checks).toBeDefined());
    expect(result.current.usage).toBeUndefined();
  });

  it("leaves a signal out when its read fails", async () => {
    bridge.sessionChecks.mockRejectedValue(new Error("GetSessionChecks is not a function"));
    bridge.hubView.mockRejectedValue(new Error("boom"));
    const { result } = renderHook(() => useThreadSignals("s1", false, []));
    await waitFor(() => expect(bridge.hubView).toHaveBeenCalled());
    await act(async () => undefined);
    expect(result.current).toEqual({ tool: undefined, checks: undefined, usage: undefined, times: {} });
  });
});

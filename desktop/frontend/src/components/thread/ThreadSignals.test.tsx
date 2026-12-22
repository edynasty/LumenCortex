import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent, Session } from "../../types";
import { SignalChips, ThreadAttention } from "./ThreadSignals";

const bridge = vi.hoisted(() => ({
  sessionChecks: vi.fn(),
  hubView: vi.fn(),
  startHubEvents: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge }));

import { useThreadSignals } from "./useThreadSignals";

const labels = copy.en;
const session = (status: string, cause?: Session["cause"]): Session => ({ id: "s1", status, goal: "g", createdAt: "", updatedAt: "", runtime: { kind: "local" }, ...(cause ? { cause } : {}) });

describe("SignalChips", () => {
  it("shows only what Core reported, never a money amount or a context percentage", () => {
    const { container, rerender } = render(<SignalChips labels={labels} />);
    expect(container).toBeEmptyDOMElement();
    rerender(<SignalChips labels={labels} checks={{ satisfied: 2, required: 3 }} usage={{ requests: 4, tokens: 18_200, estimatedTokens: 0 }} />);
    expect(screen.getByText("Checks 2/3")).toBeInTheDocument();
    expect(screen.getByText("4 requests · 18.2k tokens")).toBeInTheDocument();
    expect(container.textContent).not.toMatch(/[$%]/);
  });

  it("opens the checks page from the chip when the Inspector can show it", () => {
    const open = vi.fn();
    render(<SignalChips labels={labels} checks={{ satisfied: 3, required: 3 }} onOpenChecks={open} />);
    fireEvent.click(screen.getByRole("button", { name: /3 of 3/ }));
    expect(open).toHaveBeenCalledTimes(1);
  });
});

describe("context whisper (CP-F08)", () => {
  it("names the most pressing kind with its count and opens that item on the Context page", () => {
    const open = vi.fn();
    render(<SignalChips labels={labels} whisper={{ kind: "counterexample", count: 2, nodeId: "experience:b", total: 3 }} onOpenContext={open} />);
    const chip = screen.getByRole("button", { name: new RegExp(labels.ctxExperienceCounterexample) });
    expect(chip).toHaveTextContent(`${labels.ctxExperienceCounterexample} · 2`);
    expect(chip).toHaveClass("is-warn");
    fireEvent.click(chip);
    expect(open).toHaveBeenCalledWith("experience:b");
  });

  it("is quiet text, not a control, for a condition check where no Inspector shows the thread", () => {
    render(<SignalChips labels={labels} whisper={{ kind: "condition", count: 1, nodeId: "experience:a", total: 1 }} />);
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText(labels.ctxExperienceConditionCheck).closest(".signal-chip")).toHaveClass("is-quiet");
  });
});

describe("ThreadAttention", () => {
  it("says nothing for a thread that does not need you", () => {
    for (const status of ["completed", "created", "running"]) {
      const { container, unmount } = render(<ThreadAttention session={session(status)} running={false} statusLabel="x" statusDetail="" labels={labels} approvalShown={false} />);
      expect(container).toBeEmptyDOMElement();
      unmount();
    }
  });

  it("gives a gate one button that only takes you to the approval", () => {
    const jump = vi.fn();
    render(<ThreadAttention session={session("waiting_gate")} running={false} statusLabel="Waiting" statusDetail="" labels={labels} approvalShown onJump={jump} />);
    expect(screen.getByRole("status")).toHaveTextContent(labels.signalGate);
    fireEvent.click(screen.getByRole("button", { name: labels.signalGateAction }));
    expect(jump).toHaveBeenCalledTimes(1);
    expect(screen.getAllByRole("button")).toHaveLength(1);
  });

  it("offers no jump to an approval card Core gave no summary for", () => {
    render(<ThreadAttention session={session("waiting_gate")} running={false} statusLabel="Waiting" statusDetail="" labels={labels} approvalShown={false} onJump={() => {}} />);
    expect(screen.getByRole("status")).toHaveTextContent(labels.signalGate);
    expect(screen.queryByRole("button")).toBeNull();
  });

  // The Host row names the cause by its kind only and carries no error text (DT04-CR-01): the line says
  // the kind, as the caller labels it, and nothing that would have to be invented.
  it("shows Core's reason for a failure by its kind", () => {
    render(<ThreadAttention session={session("failed", { kind: "provider" })} running={false} statusLabel="Failed" statusDetail="Provider" labels={labels} approvalShown={false} onJump={() => {}} />);
    expect(screen.getByRole("status")).toHaveTextContent("Provider");
    expect(screen.getByRole("status")).not.toHaveTextContent("·");
  });

  it("marks an unknown status read-only and offers no action (HB-UNK-01)", () => {
    render(<ThreadAttention session={session("paused_v2")} running={false} statusLabel="paused_v2" statusDetail="" labels={labels} approvalShown onJump={() => {}} />);
    expect(screen.getByRole("status")).toHaveTextContent(labels.signalUnknown);
    expect(screen.getByRole("status")).toHaveAttribute("title", expect.stringContaining("paused_v2"));
    expect(screen.queryByRole("button")).toBeNull();
  });
});

describe("useThreadSignals", () => {
  beforeEach(() => {
    for (const fn of Object.values(bridge)) fn.mockReset();
    bridge.sessionChecks.mockResolvedValue({ sessionId: "s1", env: { head: "h", dirtyHash: "", worktreeId: "" }, checks: [{ spec: { id: "t", kind: "test", timeout: 0, required: true, source: "workspace" }, satisfied: true }] });
    bridge.hubView.mockResolvedValue({ root: "s1", generatedAt: "", cursor: 0, tasks: [], agents: [{ sessionId: "s1", role: "root", state: "idle", live: false, boundary: { event: "" }, revision: 1, spend: { requests: 3, promptTokens: 1, completionTokens: 1, totalTokens: 1200, costKnown: false } }] });
  });

  it("reads checks and spend when the thread opens and when its run ends, and never starts a Hub stream", async () => {
    const { result, rerender } = renderHook(({ running, events }: { running: boolean; events: RuntimeEvent[] }) => useThreadSignals("s1", running, events), { initialProps: { running: true, events: [] as RuntimeEvent[] } });
    await waitFor(() => expect(result.current.checks).toEqual({ satisfied: 1, required: 1 }));
    expect(result.current.usage).toEqual({ requests: 3, tokens: 1200, estimatedTokens: 0 });
    expect(bridge.hubView).toHaveBeenCalledTimes(1);

    // While running, the live events win over the Hub view read at open.
    const live: RuntimeEvent[] = [
      { seq: 1, at: "", type: "tool.start", sessionId: "s1", data: { toolCallId: "c", name: "shell", step: 2 } },
      { seq: 2, at: "", type: "budget.spend", sessionId: "s1", data: { modelRequests: 4, knownTokens: 1500 } },
    ];
    rerender({ running: true, events: live });
    expect(result.current.tool).toEqual({ name: "shell", step: 2 });
    expect(result.current.usage?.requests).toBe(4);
    expect(bridge.hubView).toHaveBeenCalledTimes(1);

    await act(async () => rerender({ running: false, events: live }));
    expect(result.current.tool).toBeUndefined();
    await waitFor(() => expect(bridge.hubView).toHaveBeenCalledTimes(2));
    expect(bridge.sessionChecks).toHaveBeenCalledTimes(2);
    expect(bridge.startHubEvents).not.toHaveBeenCalled();
  });

  // DTI-R-05: a check change re-reads the same thread; its chips stay until the new answer arrives.
  it("keeps the last signals while it re-reads the same thread, and drops them for another", async () => {
    const { result, rerender } = renderHook(({ sessionId, events }: { sessionId: string; events: RuntimeEvent[] }) => useThreadSignals(sessionId, true, events), { initialProps: { sessionId: "s1", events: [] as RuntimeEvent[] } });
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

  it("leaves a signal out when its read fails", async () => {
    bridge.sessionChecks.mockRejectedValue(new Error("GetSessionChecks is not a function"));
    bridge.hubView.mockRejectedValue(new Error("boom"));
    const { result } = renderHook(() => useThreadSignals("s1", false, []));
    await waitFor(() => expect(bridge.hubView).toHaveBeenCalled());
    await act(async () => undefined);
    expect(result.current).toEqual({ tool: undefined, checks: undefined, usage: undefined });
  });
});

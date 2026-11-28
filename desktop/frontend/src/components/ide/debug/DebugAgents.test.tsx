/*
 * Run and Debug's Agents part (module-4-debug DESIGN §3.13): the project's Agents held at a boundary,
 * read from Core's Hub view of each run in progress and read again on a pause or a resume. A row says
 * who, where and why, and opens the run's conversation on its timeline.
 */
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HubAgent, HubView } from "../../../lib/hub-types";
import { copy } from "../../../lib/i18n/app-copy";
import type { RuntimeEvent, Session } from "../../../types";
import { DebugAgents } from "./DebugAgents";
import { pausedOf } from "./usePausedAgents";

const mocks = vi.hoisted(() => ({ hubView: vi.fn(), listeners: [] as ((event: RuntimeEvent) => void)[] }));

vi.mock("../../../lib/bridge", () => ({
  bridge: { hubView: mocks.hubView },
  onRuntimeEvent: (callback: (event: RuntimeEvent) => void) => {
    mocks.listeners.push(callback);
    return () => { mocks.listeners = mocks.listeners.filter((item) => item !== callback); };
  },
}));

const labels = copy.en;
// A conversation's title is its UI title, else its goal (lib/session-ui.ts).
const sessions = [
  { id: "root-a", goal: "Provider settings refactor" },
  { id: "root-b", goal: "Release notes" },
] as unknown as Session[];

function agent(overrides: Partial<HubAgent>): HubAgent {
  return { sessionId: "x", role: "main", state: "running", live: true, boundary: { event: "" }, revision: 1, ...overrides };
}
function view(root: string, agents: HubAgent[]): HubView {
  return { root, generatedAt: "", cursor: 0, agents, tasks: [] };
}
const reviewer = agent({
  sessionId: "sub-1", parentSessionId: "root-a", role: "subagent", agent: "reviewer", state: "paused", runId: "r2",
  boundary: { event: "BeforeToolCall", step: 2, tool: "read_file" },
  paused: { runId: "r2", reason: "step_tool", boundary: "BeforeToolCall", step: 2, pausedAt: "" },
});

function emit(type: string) {
  for (const listener of mocks.listeners) listener({ seq: 1, at: "", type, sessionId: "root-a" });
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  mocks.hubView.mockReset();
  mocks.listeners = [];
});
afterEach(() => {
  vi.useRealTimers();
});

describe("pausedOf", () => {
  it("keeps live agents held at a boundary, with Core's reason only when the pause is this run's", () => {
    const earlier = agent({ sessionId: "s2", state: "paused", runId: "r9", boundary: { event: "AfterModelCall" }, paused: { runId: "r1", reason: "pause", pausedAt: "" } });
    const ended = agent({ sessionId: "s3", state: "paused", live: false });
    const running = agent({ sessionId: "s4" });
    expect(pausedOf("root-a", [reviewer, earlier, ended, running])).toEqual([
      { root: "root-a", sessionId: "sub-1", agent: "reviewer", boundary: "BeforeToolCall", step: 2, tool: "read_file", reason: "step_tool" },
      { root: "root-a", sessionId: "s2", agent: undefined, boundary: "AfterModelCall", step: undefined, tool: undefined, reason: undefined },
    ]);
  });
});

describe("DebugAgents", () => {
  it("is absent with no run in progress and asks Core nothing", () => {
    const { container } = render(<DebugAgents runs={{ activeRunIds: new Set(), sessions }} labels={labels} onOpenTimeline={vi.fn()} />);
    expect(container).toBeEmptyDOMElement();
    expect(mocks.hubView).not.toHaveBeenCalled();
  });

  it("lists a held sub-agent with who, where and why, and opens its run's conversation on the timeline", async () => {
    mocks.hubView.mockImplementation(async (root: string) => (root === "root-a" ? view("root-a", [agent({ sessionId: "root-a" }), reviewer]) : view(root, [])));
    const open = vi.fn();
    render(<DebugAgents runs={{ activeRunIds: new Set(["root-b", "root-a"]), sessions }} labels={labels} onOpenTimeline={open} />);
    const row = await screen.findByRole("button", { name: /reviewer/ });
    expect(row).toHaveTextContent("in Provider settings refactor");
    expect(row).toHaveTextContent(`${labels.dbgEventBeforeToolCall} · read_file · step 2 · Reason: ${labels.dbgReasonStepTool}`);
    expect(screen.getByRole("button", { name: new RegExp(labels.rdAgents) })).toHaveAttribute("aria-expanded", "true");
    await userEvent.click(row);
    expect(open).toHaveBeenCalledWith("root-a");
  });

  it("lists an agent once when its own run and its parent's tree both show it, and skips a run that ended meanwhile", async () => {
    mocks.hubView.mockImplementation(async (root: string) => {
      if (root === "gone") throw new Error("session not found");
      return view(root, [reviewer]);
    });
    render(<DebugAgents runs={{ activeRunIds: new Set(["root-a", "sub-1", "gone"]), sessions }} labels={labels} onOpenTimeline={vi.fn()} />);
    expect(await screen.findAllByRole("button", { name: /reviewer/ })).toHaveLength(1);
  });

  it("reads again once after a burst of pauses and resumes, and goes when the agent moves on", async () => {
    mocks.hubView.mockResolvedValueOnce(view("root-a", [reviewer]));
    render(<DebugAgents runs={{ activeRunIds: new Set(["root-a"]), sessions }} labels={labels} onOpenTimeline={vi.fn()} />);
    await screen.findByRole("button", { name: /reviewer/ });
    expect(mocks.hubView).toHaveBeenCalledTimes(1);

    mocks.hubView.mockResolvedValue(view("root-a", [{ ...reviewer, state: "running" }]));
    act(() => {
      emit("agent.resumed");
      emit("agent.paused");
      emit("agent.resumed");
      emit("tool.start");
    });
    await act(async () => { await vi.advanceTimersByTimeAsync(200); });
    expect(mocks.hubView).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole("button", { name: /reviewer/ })).toBeNull();
  });

  it("drops a read that a newer one overtook", async () => {
    let first: (value: HubView) => void = () => {};
    mocks.hubView.mockImplementationOnce(() => new Promise<HubView>((resolve) => { first = resolve; }));
    const { rerender } = render(<DebugAgents runs={{ activeRunIds: new Set(["root-a"]), sessions }} labels={labels} onOpenTimeline={vi.fn()} />);
    // The run ended: the newer read (no runs) lands first, then the older one answers.
    rerender(<DebugAgents runs={{ activeRunIds: new Set(), sessions }} labels={labels} onOpenTimeline={vi.fn()} />);
    await act(async () => { first(view("root-a", [reviewer])); });
    expect(screen.queryByRole("button", { name: /reviewer/ })).toBeNull();
  });
});

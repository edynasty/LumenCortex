import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HubAgent, HubCommandOutcome, HubEventNotice, HubView, WorkerMessage } from "../../lib/hub-types";
import type { HostEvent, HostEventsPage, RuntimeEvent } from "../../types";
import { fill } from "../../lib/i18n/fill";
import { formatByteSize } from "../../lib/omp-import";
import { TimelineView } from "./TimelineView";

const mocks = vi.hoisted(() => ({
  hubView: vi.fn(),
  controlHub: vi.fn(),
  startHubEvents: vi.fn(),
  stopHubEvents: vi.fn(),
  workerMessages: vi.fn(),
  configureHub: vi.fn(),
  sendWorkerMessage: vi.fn(),
  startProposedTask: vi.fn(),
  cancelSubtree: vi.fn(),
  resumeRuntimeEvents: vi.fn(),
  eventsHistory: vi.fn(),
  runtimeEventDetails: vi.fn(),
  onHubEvent: vi.fn(),
  onRuntimeEvent: vi.fn(),
  agentDebugSnapshot: vi.fn(),
  watchAgentDebug: vi.fn(),
  controlAgentDebug: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent, onRuntimeEvent: mocks.onRuntimeEvent }));

const labels = copy.en;

function agent(patch: Partial<HubAgent> = {}): HubAgent {
  return {
    sessionId: "s1",
    role: "main",
    agent: "lead",
    model: "test/a",
    state: "running",
    live: true,
    boundary: { event: "BeforeModelCall", step: 2 },
    startedAt: "2026-11-11T00:00:00Z",
    spend: { requests: 2, promptTokens: 10, completionTokens: 5, totalTokens: 15, costKnown: false },
    revision: 7,
    ...patch,
  };
}

function view(patch: Partial<HubView> = {}): HubView {
  return {
    root: "s1",
    generatedAt: "2026-11-11T00:00:00Z",
    eventCursor: { state: "available", cursor: "c1.12" },
    agents: [
      agent(),
      agent({
        sessionId: "c1",
        parentSessionId: "s1",
        role: "subagent",
        agent: "scout",
        boundary: { event: "BeforeToolCall", tool: "bash" },
        currentTool: { name: "bash" },
        revision: 3,
      }),
    ],
    tasks: [{
      id: "t1", goal: "read the logs", state: "running", workerId: "c1", dependsOn: [],
      lease: { rootId: "s1", unitId: "t1", holder: "c1", leaseId: "l1", expiresAt: "2026-11-11T01:00:00Z", updatedAt: "2026-11-11T00:00:00Z" },
    }],
    ...patch,
  };
}

function outcome(patch: Partial<HubCommandOutcome> = {}): HubCommandOutcome {
  return { status: "accepted", verb: "pause", commandId: "cmd", agent: agent({ state: "pause_requested" }), expectedRevision: 7, revision: 8, ...patch };
}

function hubEvent(seq: number, type: string, data: Record<string, unknown> = {}): HostEvent {
  return { id: `h${seq}`, schemaVersion: 1, reliability: "durable", cursor: `c1.${seq}`, at: "2026-11-11T00:00:00Z", type, sessionId: "s1", data };
}

function runtimeEvent(cursor: number, type: string, patch: Partial<RuntimeEvent> = {}): RuntimeEvent {
  return { id: `e${cursor}`, seq: cursor, cursor, sessionId: "s1", runId: "r1", at: `2026-11-11T00:00:${String(cursor).padStart(2, "0")}Z`, type, data: {}, ...patch };
}

/** Core's history as the Host returns it: the same events, an opaque cursor, no correlation id. */
function historyPage(events: RuntimeEvent[], after: string): HostEventsPage {
  const from = after ? Number(after.slice(3)) : 0;
  const rows = events.filter((event) => (event.cursor ?? 0) > from);
  return {
    events: rows.map((event) => ({ id: event.id!, type: event.type, schemaVersion: 1, reliability: "durable", sessionId: event.sessionId, runId: event.runId, at: event.at, cursor: `c1.${event.cursor}`, data: event.data })),
    nextCursor: rows.length ? `c1.${rows.at(-1)!.cursor}` : after || undefined,
    hasMore: false,
  };
}

const EVENTS = [
  runtimeEvent(1, "run.started"),
  runtimeEvent(2, "llm.request", { data: { step: 1, messages: 3 } }),
  runtimeEvent(3, "tool.start", { data: { toolCallId: "k1", name: "bash", step: 2 } }),
  runtimeEvent(5, "tool.end", { data: { toolCallId: "k1", name: "bash", ok: false, step: 2 } }),
];

// Notices the tests send come from the stream the panel started last, numbered in order.
let emit: (notice: Omit<HubEventNotice, "stream" | "seq">) => void;
let streamId = 0;
let seq = 0;
let width = 1440;

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset();
  localStorage.removeItem("lcx-agent-debug");
  mocks.agentDebugSnapshot.mockResolvedValue({ runId: "r1", state: "running", revision: 7, boundary: { event: "", step: 0 }, breakpoints: [] });
  mocks.controlAgentDebug.mockResolvedValue({ runId: "r1", state: "running", revision: 8, boundary: { event: "", step: 0 }, breakpoints: [] });
  // The Embedded answer: no watch, so the detail relies on its revision-driven reads alone.
  mocks.watchAgentDebug.mockResolvedValue({ items: [], unavailable: true });
  mocks.hubView.mockResolvedValue(view());
  mocks.workerMessages.mockResolvedValue({ messages: [], hasMore: false });
  streamId = 0;
  mocks.startHubEvents.mockImplementation(() => { streamId += 1; seq = 0; return Promise.resolve(streamId); });
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.onHubEvent.mockImplementation((callback: (notice: HubEventNotice) => void) => {
    emit = notice => callback({ ...notice, stream: streamId, seq: ++seq });
    return () => undefined;
  });
  mocks.onRuntimeEvent.mockImplementation(() => () => undefined);
  mocks.resumeRuntimeEvents.mockImplementation(async ({ sessionId, after }: { sessionId: string; after: string }) => {
    const page = historyPage(sessionId === "s1" ? EVENTS : [runtimeEvent(9, "llm.request", { sessionId: "c1" })], after);
    const cursor = page.nextCursor ?? "";
    return { ...page, cursor, highWatermark: cursor, prunedThrough: "" };
  });
  mocks.eventsHistory.mockImplementation((sessionId: string, after: string) => Promise.resolve(historyPage(sessionId === "s1" ? EVENTS : [runtimeEvent(9, "llm.request", { sessionId: "c1" })], after)));
  mocks.runtimeEventDetails.mockResolvedValue({ contentStatus: "metadata_only" });
  mocks.controlHub.mockResolvedValue(outcome());
  width = 1440;
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => ({ width, height: 800, top: 0, left: 0, right: width, bottom: 800, x: 0, y: 0, toJSON: () => ({}) }));
  // jsdom lays nothing out and has no scrollIntoView; the list calls it to keep the selected row visible.
  Element.prototype.scrollIntoView = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
});

const onOpenSession = vi.fn();

async function timeline() {
  const result = render(<TimelineView rootSessionId="s1" labels={labels} onOpenSession={onOpenSession} />);
  await screen.findByRole("heading", { name: "lead" });
  return result;
}

const agentsColumn = () => screen.getByRole("navigation", { name: labels.hubAgents });
const detail = () => screen.getByRole("region", { name: labels.tlDetails });

describe("TimelineView: layout", () => {
  it("lays out agents, events and detail side by side at 1440", async () => {
    const { container } = await timeline();
    expect(container.querySelector(".timeline")).toHaveAttribute("data-layout", "wide");
    expect(within(agentsColumn()).getByRole("button", { name: /^lead/ })).toHaveAttribute("aria-pressed", "true");
    expect(within(agentsColumn()).getByRole("button", { name: /^scout/ })).toBeInTheDocument();
    expect(within(agentsColumn()).getByText("read the logs")).toBeInTheDocument();
    expect(await screen.findByRole("listbox", { name: labels.tlEvents })).toBeInTheDocument();
  });

  it("moves the agent tree into a toolbar menu at 1024", async () => {
    width = 1024;
    const { container } = await timeline();
    expect(container.querySelector(".timeline")).toHaveAttribute("data-layout", "medium");
    expect(screen.queryByRole("navigation", { name: labels.hubAgents })).not.toBeInTheDocument();
    expect(screen.getByRole("toolbar", { name: labels.tlToolbar })).toContainElement(screen.getByRole("button", { name: labels.hubAgents }));
    // The root's tasks are reached from its detail.
    expect(within(detail()).getByText("read the logs")).toBeInTheDocument();
  });

  it("opens the detail over the list at 560 and gives focus back on Escape", async () => {
    width = 560;
    const user = userEvent.setup();
    render(<TimelineView rootSessionId="s1" labels={labels} onOpenSession={onOpenSession} />);
    const list = await screen.findByRole("listbox", { name: labels.tlEvents });
    expect(screen.queryByRole("region", { name: labels.tlDetails })).not.toBeInTheDocument();
    list.focus();
    await user.keyboard("{ArrowDown}{Enter}");
    expect(await screen.findByRole("region", { name: labels.tlDetails })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(list).toHaveFocus());
  });
});

describe("TimelineView: events", () => {
  it("groups the window by run, pairs the tool call and says how it ended in words", async () => {
    await timeline();
    const list = await screen.findByRole("listbox", { name: labels.tlEvents });
    const rows = within(list).getAllByRole("option");
    expect(rows).toHaveLength(3);
    expect(rows[2]).toHaveTextContent("bash");
    expect(rows[2]).toHaveTextContent("step 2");
    expect(rows[2]).toHaveTextContent(`2 s · ${labels.tlFailed}`);
    expect(screen.getByText(labels.tlInProgress)).toBeInTheDocument();
    // The group is named by its header; title and state are separate words, not run together.
    expect(within(list).getByRole("group", { name: new RegExp(`\\d · ${labels.tlInProgress}$`) })).toBeInTheDocument();
    expect(screen.getByText("3 events")).toBeInTheDocument();
  });

  it("follows the keyboard with the detail and reads Core's event details for the row", async () => {
    const user = userEvent.setup();
    await timeline();
    const list = await screen.findByRole("listbox", { name: labels.tlEvents });
    list.focus();
    await user.keyboard("{End}");
    expect(within(list).getAllByRole("option")[2]).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(mocks.runtimeEventDetails).toHaveBeenCalledWith("s1", "e5"));
    expect(await within(detail()).findByText(labels.tlContentMetadata)).toBeInTheDocument();
    await user.keyboard("{Home}");
    expect(within(list).getAllByRole("option")[0]).toHaveAttribute("aria-selected", "true");
  });

  it("says the arguments and result are Core's bounded copy from the transcript", async () => {
    const user = userEvent.setup();
    mocks.runtimeEventDetails.mockResolvedValue({ arguments: { command: "go test" }, result: { content: "ok" }, contentStatus: "bounded_transcript" });
    await timeline();
    const list = await screen.findByRole("listbox", { name: labels.tlEvents });
    list.focus();
    await user.keyboard("{End}");
    expect(await within(detail()).findByRole("region", { name: labels.tlResult })).toBeInTheDocument();
    expect(within(detail()).getByText(labels.tlContentBounded)).toBeInTheDocument();
  });

  it("says which part the Host left out for its size, and draws no box for it", async () => {
    const user = userEvent.setup();
    mocks.runtimeEventDetails.mockResolvedValue({ arguments: { command: "go test" }, resultBytes: 70 << 10, contentOmitted: true, contentStatus: "bounded_transcript" });
    await timeline();
    const list = await screen.findByRole("listbox", { name: labels.tlEvents });
    list.focus();
    await user.keyboard("{End}");
    expect(await within(detail()).findByRole("region", { name: labels.tlArguments })).toBeInTheDocument();
    expect(within(detail()).queryByRole("region", { name: labels.tlResult })).toBeNull();
    expect(within(detail()).getByText(fill(labels.tlContentOmitted, { parts: `${labels.tlResult} ${formatByteSize(70 << 10)}` }))).toBeInTheDocument();
  });

  it("says nothing about the content as complete when Core names a status this Desktop does not know", async () => {
    const user = userEvent.setup();
    mocks.runtimeEventDetails.mockResolvedValue({ contentStatus: "unavailable" });
    await timeline();
    const list = await screen.findByRole("listbox", { name: labels.tlEvents });
    list.focus();
    await user.keyboard("{End}");
    expect(await within(detail()).findByText(labels.tlContentUnavailable)).toBeInTheDocument();
    expect(within(detail()).queryByText(labels.tlContentBounded)).toBeNull();
  });

  it("draws the disclosure of a folded section with the icon set, not a text glyph", async () => {
    await timeline();
    const summaries = [...detail().querySelectorAll("details > summary")];
    expect(summaries.length).toBeGreaterThan(0);
    for (const summary of summaries) expect(summary.querySelector("svg")).not.toBeNull();
  });

  it("filters the window to problems and writes the count with its denominator", async () => {
    const user = userEvent.setup();
    await timeline();
    await screen.findByRole("listbox", { name: labels.tlEvents });
    await user.click(screen.getByRole("radio", { name: labels.tlFilterProblems }));
    expect(within(screen.getByRole("listbox", { name: labels.tlEvents })).getAllByRole("option")).toHaveLength(1);
    expect(screen.getByText("1 of 3 events")).toBeInTheDocument();
  });

  it("switches the event list to an agent's own session when the agent is chosen", async () => {
    const user = userEvent.setup();
    await timeline();
    await user.click(within(agentsColumn()).getByRole("button", { name: /^scout/ }));
    await waitFor(() => expect(mocks.eventsHistory).toHaveBeenCalledWith("c1", expect.any(String), expect.any(Number)));
    expect(await screen.findByRole("listbox", { name: "Events of scout" })).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "scout" })).toBeInTheDocument();
  });
});

describe("TimelineView: Hub", () => {
  it("starts the live stream at the end of the history and re-reads the view when it opens", async () => {
    await timeline();
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenCalledWith("s1", ""));
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: "c1.12", events: [], opened: true });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("re-reads the view when the stream handled an event by refreshing", async () => {
    await timeline();
    await within(agentsColumn()).findByText(labels.hubLive);
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: "c1.14", events: [], refresh: true });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("rebuilds from the view and starts at the end, not from the cursor, after a resync", async () => {
    await timeline();
    await within(agentsColumn()).findByText(labels.hubLive);
    emit({ sessionId: "s1", cursor: "c1.40", events: [hubEvent(40, "tool.end")] });
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: "c1.40", events: [], closed: true, end: "resync", reset: true, error: "resync" });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenCalledTimes(2));
    expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "");
    expect(mocks.startHubEvents).not.toHaveBeenCalledWith("s1", "c1.40");
  });

  it("writes no start time for an agent that is not running: Core sends Go's zero time for it", async () => {
    mocks.hubView.mockResolvedValue(view({ agents: [agent({ state: "completed", live: false, startedAt: "0001-01-01T00:00:00Z" })] }));
    await timeline();
    const started = within(detail()).getByText(labels.hubStartedLabel).nextElementSibling;
    expect(started).toHaveTextContent("—");
  });

  it("re-reads the view when a run stops outside a Hub command", async () => {
    await timeline();
    await within(agentsColumn()).findByText(labels.hubLive);
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: "c1.13", events: [hubEvent(13, "run.stopped", { reason: "completed" })] });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  // The backend passes on a durable event of a reviewed type only because the panel re-reads Core's view
  // for it (DT04-CR13-R-01, §12.2): types without a handling of their own here are no exception.
  it.each(["budget.spend", "llm.complete", "hub.state.error", "worktree.created", "checks.approved"])(
    "re-reads the view for an applied %s event",
    async (type) => {
      await timeline();
      await within(agentsColumn()).findByText(labels.hubLive);
      const before = mocks.hubView.mock.calls.length;
      emit({ sessionId: "s1", cursor: "c1.15", events: [hubEvent(15, type)] });
      await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
    },
  );

  it("falls back to the view when the stream ends and reconnects from its cursor", async () => {
    await timeline();
    await within(agentsColumn()).findByText(labels.hubLive);
    const beforeEvent = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: "c1.40", events: [hubEvent(40, "tool.end")] });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(beforeEvent));
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: "c1.40", events: [], closed: true, error: "the runtime closed the event stream" });
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c1.40"));
    expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before);
    expect(await within(agentsColumn()).findByText(labels.hubLive)).toBeInTheDocument();
  });

  it("says why the stream ended when it cannot reconnect, and polls", async () => {
    mocks.startHubEvents.mockReset();
    mocks.startHubEvents.mockImplementationOnce(() => { streamId += 1; seq = 0; return Promise.resolve(streamId); }).mockRejectedValue(new Error("no workspace is open"));
    await timeline();
    await within(agentsColumn()).findByText(labels.hubLive);
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: "c1.40", events: [hubEvent(40, "tool.end")] });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
    emit({ sessionId: "s1", cursor: "c1.40", events: [], closed: true, error: "the runtime closed the event stream" });
    // Generous waits: the reconnect runs through real timers, and a loaded full run (1 of 2 on
    // 2026-11-28) took longer than Testing Library's default second.
    const slow = { timeout: 5000 };
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", "c1.40"), slow);
    expect(await within(agentsColumn()).findByText(/the runtime closed the event stream/, {}, slow)).toBeInTheDocument();
    expect(await within(agentsColumn()).findByText(/no workspace is open/, {}, slow)).toBeInTheDocument();
    expect(within(agentsColumn()).getByText(labels.tlPolling)).toBeInTheDocument();
  }, 15000);

  it("shows the repaired gap when Core's live buffer dropped deliveries", async () => {
    await timeline();
    emit({ sessionId: "s1", events: [], cursor: "c1.30", gap: { lost: 4 }, repaired: true });
    expect(await screen.findByText(/dropped 4 events/)).toBeInTheDocument();
    expect(screen.getByText(/Resumed from the cursor/)).toBeInTheDocument();
  });

  it("sends pause as a Hub command carrying the revision the view was read at", async () => {
    const user = userEvent.setup();
    await timeline();
    await user.click(within(detail()).getByRole("button", { name: labels.hubPause }));
    expect(mocks.controlHub).toHaveBeenCalledWith(expect.objectContaining({
      sessionId: "s1", verb: "pause", expectedRevision: 7, commandId: expect.any(String),
    }));
  });

  it("shows the stale-revision refusal and reads the view again without pretending the command ran", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "rejected", code: "stale_revision", error: "hub command is stale", agent: undefined }));
    await timeline();
    const before = mocks.hubView.mock.calls.length;
    await user.click(within(detail()).getByRole("button", { name: labels.hubPause }));
    expect(await within(detail()).findByText(labels.hubCommandStale)).toBeInTheDocument();
    expect(within(detail()).getByRole("button", { name: labels.hubPause })).toBeInTheDocument();
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("does not resend a command whose first execution has no recorded outcome", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "pending", code: "pending", error: "hub command outcome is not recorded yet" }));
    await timeline();
    const before = mocks.hubView.mock.calls.length;
    await user.click(within(detail()).getByRole("button", { name: labels.hubPause }));
    expect(await within(detail()).findByText(labels.hubCommandPending)).toBeInTheDocument();
    expect(mocks.controlHub).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("queues a steer and marks it applied from Core's steer events", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "accepted", verb: "steer", note: "steer queued" }));
    await timeline();
    await user.type(within(detail()).getByLabelText(labels.hubSteer), "fix the rollback");
    await user.click(within(detail()).getByRole("button", { name: labels.hubSteerSend }));
    await waitFor(() => expect(within(detail()).getByText(labels.hubSteerQueued)).toBeInTheDocument());
    const command = mocks.controlHub.mock.calls.at(-1)?.[0];
    expect(command).toMatchObject({ verb: "steer", args: { text: "fix the rollback" }, expectedRevision: 7 });

    emit({ sessionId: "s1", cursor: "c1.21", events: [hubEvent(20, "agent.steer.queued", { commandId: command.commandId, steerSeq: 1 })] });
    emit({ sessionId: "s1", cursor: "c1.22", events: [hubEvent(21, "agent.steer.applied", { commandId: command.commandId, steerSeq: 1 })] });
    expect(await within(detail()).findByText(labels.hubSteerApplied)).toBeInTheDocument();
    expect(within(detail()).getByText("fix the rollback")).toBeInTheDocument();
  });

  it("treats a steer Core ran without recording its outcome as sent and re-reads the view", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "accepted", verb: "steer", code: "unrecorded", error: "hub command ran but its outcome was not recorded" }));
    await timeline();
    await user.type(within(detail()).getByLabelText(labels.hubSteer), "fix the rollback");
    const before = mocks.hubView.mock.calls.length;
    await user.click(within(detail()).getByRole("button", { name: labels.hubSteerSend }));
    expect(await within(detail()).findByText(labels.hubCommandUnrecorded)).toBeInTheDocument();
    expect(within(detail()).getByLabelText(labels.hubSteer)).toHaveValue("");
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("hands off with a target session and a note", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "accepted", verb: "handoff", target: "c1", note: "handoff started" }));
    await timeline();
    await user.click(within(detail()).getByText(labels.hubHandoff));
    await user.selectOptions(within(detail()).getByLabelText(labels.hubHandoffTarget), "c1");
    await user.type(within(detail()).getByLabelText(labels.hubHandoffNote), "continue in the worktree");
    await user.click(within(detail()).getByRole("button", { name: labels.hubHandoffSend }));
    expect(mocks.controlHub).toHaveBeenCalledWith(expect.objectContaining({
      verb: "handoff", args: expect.objectContaining({ target: "c1", note: "continue in the worktree" }),
    }));
    expect(await within(detail()).findByText("Handed off to c1")).toBeInTheDocument();
  });

  it("messages the chosen agent and re-reads the view after the send", async () => {
    const user = userEvent.setup();
    mocks.sendWorkerMessage.mockResolvedValue({ seq: 2, rootId: "s1", senderId: "s1", recipientId: "c1", id: "m2", body: "go", createdAt: "2026-11-11T00:00:00Z" });
    await timeline();
    await user.click(within(agentsColumn()).getByRole("button", { name: /^scout/ }));
    await screen.findByRole("heading", { name: "scout" });
    await user.type(within(detail()).getByLabelText(labels.hubBody), "go");
    const before = mocks.hubView.mock.calls.length;
    await user.click(within(detail()).getByRole("button", { name: labels.hubSend }));
    await waitFor(() => expect(mocks.sendWorkerMessage).toHaveBeenCalledWith("s1", "c1", expect.any(String), "go"));
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("does not offer the root agent a message box to itself", async () => {
    await timeline();
    expect(within(detail()).queryByLabelText(labels.hubBody)).not.toBeInTheDocument();
  });

  it("shows worker message delivery state", async () => {
    const message: WorkerMessage = {
      seq: 1, rootId: "s1", senderId: "s1", recipientId: "c1", id: "m1", body: "look here",
      createdAt: "2026-11-11T00:00:00Z", delivery: "acked", ackedAt: "2026-11-11T00:01:00Z",
    };
    mocks.workerMessages.mockResolvedValue({ messages: [message], hasMore: false });
    await timeline();
    expect(await within(detail()).findByText(labels.hubDeliveryAcked)).toBeInTheDocument();
    expect(within(detail()).getByText("look here")).toBeInTheDocument();
  });

  it("shows a task's worker and lease, and starts a task only when it is ready", async () => {
    const user = userEvent.setup();
    await timeline();
    await user.click(within(agentsColumn()).getByRole("button", { name: /^read the logs/ }));
    const task = detail();
    expect(within(task).getByText("read the logs")).toBeInTheDocument();
    expect(within(task).getByRole("button", { name: "scout" })).toBeInTheDocument();
    expect(within(task).getByText(/^c1 · /)).toBeInTheDocument();
    expect(within(task).getByRole("button", { name: labels.hubStart })).toBeDisabled();
  });
});

describe("TimelineView: agent debugging", () => {
  const savedPoint = { id: "pp-1", event: "BeforeToolCall", tool: "read_file", enabled: true };
  const savePlan = (points: object[]) => localStorage.setItem("lcx-agent-debug", JSON.stringify({ s1: { points, pauseNext: false, usedAt: 1 } }));
  const withRoot = (patch: Partial<HubAgent>) => mocks.hubView.mockResolvedValue(view({ agents: [agent({ runId: "r1", ...patch })] }));
  const bar = () => within(detail()).getByRole("group", { name: labels.dbgBar });

  it("shows where a paused run stopped and why, in words, with continue and the steps in place of pause", async () => {
    savePlan([savedPoint]);
    withRoot({ state: "paused", boundary: { event: "BeforeToolCall", tool: "read_file", step: 3 }, paused: { runId: "r1", reason: "pp-1", pausedAt: "2026-11-11T00:00:00Z" } });
    await timeline();
    expect(bar()).toHaveTextContent("Stopped: Before a tool call · read_file · step 3");
    expect(bar()).toHaveTextContent("Reason: Pause point “Before a tool call · only read_file”");
    expect(within(bar()).getByRole("button", { name: labels.dbgStepAgent })).toHaveAttribute("title", labels.dbgStepAgentHint);
    expect(within(detail()).queryByRole("button", { name: labels.hubPause })).not.toBeInTheDocument();
  });

  it("continues and steps through the Hub, carrying the view's revision; the step menu says where each stops", async () => {
    const user = userEvent.setup();
    withRoot({ state: "paused", boundary: { event: "AfterModelCall", step: 1 }, paused: { runId: "r1", reason: "pause", pausedAt: "2026-11-11T00:00:00Z" } });
    mocks.controlHub.mockResolvedValue(outcome({ verb: "step", agent: agent({ runId: "r1", state: "running" }) }));
    await timeline();
    expect(bar()).toHaveTextContent(`Reason: ${labels.dbgReasonPause}`);
    await user.click(within(bar()).getByRole("button", { name: labels.dbgStepTo }));
    const menu = screen.getByRole("menu", { name: labels.dbgStepTo });
    expect(within(menu).getByRole("menuitem", { name: new RegExp(labels.dbgStepTool) })).toHaveTextContent(labels.dbgStepToolHint);
    await user.click(within(menu).getByRole("menuitem", { name: new RegExp(labels.dbgStepTool) }));
    expect(mocks.controlHub).toHaveBeenLastCalledWith(expect.objectContaining({ sessionId: "s1", runId: "r1", verb: "step", args: { unit: "tool" }, expectedRevision: 7 }));
    // The answer put the agent back to running: the bar goes and pause comes back.
    expect(await within(detail()).findByRole("button", { name: labels.hubPause })).toBeInTheDocument();
    expect(within(detail()).queryByRole("group", { name: labels.dbgBar })).not.toBeInTheDocument();
  });

  it("sends each step with its own unit: next boundary is agent, the menu's are model, tool and turn", async () => {
    const user = userEvent.setup();
    const held: Partial<HubAgent> = { state: "paused", boundary: { event: "AfterModelCall", step: 1 }, paused: { runId: "r1", reason: "pause", pausedAt: "2026-11-11T00:00:00Z" } };
    withRoot(held);
    // Core's answer keeps the agent held, so every step is pressed from the same bar.
    mocks.controlHub.mockImplementation(async () => outcome({ verb: "step", agent: agent({ runId: "r1", ...held }) }));
    await timeline();
    await user.click(within(bar()).getByRole("button", { name: labels.dbgStepAgent }));
    await waitFor(() => expect(mocks.controlHub).toHaveBeenCalledTimes(1));
    for (const label of [labels.dbgStepModel, labels.dbgStepTool, labels.dbgStepTurn]) {
      await waitFor(() => expect(within(bar()).getByRole("button", { name: labels.dbgStepTo })).toBeEnabled());
      await user.click(within(bar()).getByRole("button", { name: labels.dbgStepTo }));
      await user.click(within(screen.getByRole("menu", { name: labels.dbgStepTo })).getByRole("menuitem", { name: new RegExp(`^${label}`) }));
    }
    await waitFor(() => expect(mocks.controlHub).toHaveBeenCalledTimes(4));
    expect(mocks.controlHub.mock.calls.map(([command]) => [command.verb, command.args, command.expectedRevision])).toEqual([
      ["step", { unit: "agent" }, 7], ["step", { unit: "model" }, 7], ["step", { unit: "tool" }, 7], ["step", { unit: "turn" }, 7],
    ]);
  });

  it("says a stop at a pause point this machine did not set is one, and disables the steps while pausing", async () => {
    withRoot({ state: "paused", boundary: { event: "BeforeDelivery" }, paused: { runId: "r1", reason: "bp-elsewhere", pausedAt: "2026-11-11T00:00:00Z" } });
    const { unmount } = await timeline();
    expect(bar()).toHaveTextContent(labels.dbgReasonOtherPoint);
    unmount();
    withRoot({ state: "pause_requested" });
    await timeline();
    expect(bar()).toHaveTextContent(labels.dbgPausing);
    expect(within(bar()).getByRole("button", { name: labels.dbgContinue })).toBeDisabled();
    expect(within(bar()).getByRole("button", { name: labels.dbgStepAgent })).toBeDisabled();
  });

  it("saves a new pause point and sends the live run the whole table at its debug revision", async () => {
    const user = userEvent.setup();
    withRoot({});
    mocks.agentDebugSnapshot.mockResolvedValue({ runId: "r1", state: "running", revision: 9, boundary: { event: "", step: 0 }, breakpoints: [] });
    await timeline();
    await waitFor(() => expect(mocks.agentDebugSnapshot).toHaveBeenCalledWith("s1"));
    await user.click(within(detail()).getByText(labels.dbgPoints));
    await user.type(within(detail()).getByLabelText(labels.dbgPointTool), "bash");
    await user.click(within(detail()).getByRole("button", { name: labels.dbgPointAdd }));
    expect(mocks.controlAgentDebug).toHaveBeenCalledWith({
      sessionId: "s1", runId: "r1", revision: 9, action: "breakpoints",
      breakpoints: [{ id: expect.stringMatching(/^pp-/), event: "BeforeToolCall", tool: "bash", enabled: true }],
    });
    expect(within(detail()).getByRole("checkbox", { name: "Before a tool call · only bash" })).toBeChecked();
  });

  it("removes a pause point and sends the live run the rest of the table", async () => {
    const user = userEvent.setup();
    const other = { id: "pp-2", event: "BeforeDelivery", enabled: true };
    savePlan([savedPoint, other]);
    withRoot({});
    mocks.agentDebugSnapshot.mockResolvedValue({ runId: "r1", state: "running", revision: 7, boundary: { event: "", step: 0 }, breakpoints: [savedPoint, other] });
    await timeline();
    await waitFor(() => expect(mocks.agentDebugSnapshot).toHaveBeenCalledWith("s1"));
    await user.click(await within(detail()).findByRole("button", { name: fill(labels.dbgPointRemove, { point: "Before a tool call · only read_file" }) }));
    expect(mocks.controlAgentDebug).toHaveBeenCalledWith({ sessionId: "s1", runId: "r1", revision: 7, action: "breakpoints", breakpoints: [other] });
    expect(within(detail()).queryByRole("checkbox", { name: "Before a tool call · only read_file" })).not.toBeInTheDocument();
  });

  it("says when the live run did not start with the saved points and sends them only when asked", async () => {
    const user = userEvent.setup();
    savePlan([savedPoint]);
    withRoot({});
    await timeline();
    expect(await within(detail()).findByText(labels.dbgPointsNotApplied, { exact: false })).toBeInTheDocument();
    expect(mocks.controlAgentDebug).not.toHaveBeenCalled();
    await user.click(within(detail()).getByRole("button", { name: labels.dbgPointsApply }));
    expect(mocks.controlAgentDebug).toHaveBeenCalledWith(expect.objectContaining({ action: "breakpoints", revision: 7, breakpoints: [savedPoint] }));
  });

  it("counts the run's pause points this machine did not set, and clears them only when asked", async () => {
    const user = userEvent.setup();
    withRoot({});
    mocks.agentDebugSnapshot.mockResolvedValue({ runId: "r1", state: "running", revision: 7, boundary: { event: "", step: 0 }, breakpoints: [savedPoint] });
    await timeline();
    expect(await within(detail()).findByText(labels.dbgPointsForeign(1), { exact: false })).toBeVisible();
    expect(mocks.controlAgentDebug).not.toHaveBeenCalled();
    await user.click(within(detail()).getByRole("button", { name: labels.dbgPointsClear }));
    expect(mocks.controlAgentDebug).toHaveBeenCalledWith(expect.objectContaining({ action: "breakpoints", breakpoints: [] }));
  });

  it("keeps the edit and says the run moved on when Core finds the debug revision stale", async () => {
    const user = userEvent.setup();
    savePlan([savedPoint]);
    withRoot({});
    mocks.agentDebugSnapshot.mockResolvedValue({ runId: "r1", state: "running", revision: 7, boundary: { event: "", step: 0 }, breakpoints: [savedPoint] });
    mocks.controlAgentDebug.mockRejectedValue(new Error("debug control is stale; refresh the run snapshot"));
    await timeline();
    const box = await within(detail()).findByRole("checkbox", { name: "Before a tool call · only read_file" });
    await user.click(box);
    expect(await within(detail()).findByRole("alert")).toHaveTextContent(labels.hubCommandStale);
    expect(box).not.toBeChecked();
  });

  it("offers no steps for a pause whose run ended with the app, and says why", async () => {
    withRoot({ state: "interrupted(paused)", live: false, paused: { runId: "r1", reason: "pause", pausedAt: "2026-11-11T00:00:00Z" } });
    await timeline();
    expect(within(detail()).getByText(labels.dbgInterruptedPaused)).toBeInTheDocument();
    expect(within(detail()).queryByRole("group", { name: labels.dbgBar })).not.toBeInTheDocument();
    expect(mocks.agentDebugSnapshot).not.toHaveBeenCalled();
  });
});

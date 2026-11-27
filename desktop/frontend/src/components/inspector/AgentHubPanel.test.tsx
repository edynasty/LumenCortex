import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { HubAgent, HubCommandOutcome, HubEventNotice, HubView, WorkerMessage } from "../../lib/hub-types";
import { AgentHubPanel } from "./AgentHubPanel";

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
  onHubEvent: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks, onHubEvent: mocks.onHubEvent }));

const labels = copy.en;

function agent(patch: Partial<HubAgent> = {}): HubAgent {
  return {
    sessionId: "s1",
    role: "main",
    agent: "agent",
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
    cursor: 12,
    agents: [
      agent(),
      agent({
        sessionId: "c1",
        parentSessionId: "s1",
        role: "subagent",
        agent: "scout",
        state: "running",
        boundary: { event: "BeforeToolCall", tool: "bash" },
        currentTool: { name: "bash" },
        revision: 3,
      }),
    ],
    tasks: [{ id: "t1", goal: "one", state: "running", workerId: "c1", dependsOn: [] }],
    leases: [{ rootId: "s1", unitId: "t1", holder: "c1", leaseId: "l1", expiresAt: "2026-11-11T01:00:00Z", updatedAt: "2026-11-11T00:00:00Z" }],
    ...patch,
  };
}

function outcome(patch: Partial<HubCommandOutcome> = {}): HubCommandOutcome {
  return {
    status: "accepted",
    verb: "pause",
    commandId: "cmd",
    agent: agent({ state: "pause_requested" }),
    expectedRevision: 7,
    revision: 8,
    ...patch,
  };
}

function event(seq: number, type: string, data: Record<string, unknown> = {}) {
  return { seq, at: "2026-11-11T00:00:00Z", type, sessionId: "s1", data };
}

let emit: (notice: HubEventNotice) => void;

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset();
  mocks.hubView.mockResolvedValue(view());
  mocks.workerMessages.mockResolvedValue({ messages: [], cursor: 0, hasMore: false });
  mocks.startHubEvents.mockResolvedValue(true);
  mocks.stopHubEvents.mockResolvedValue(undefined);
  mocks.onHubEvent.mockImplementation((callback: (notice: HubEventNotice) => void) => {
    emit = callback;
    return () => undefined;
  });
  mocks.controlHub.mockResolvedValue(outcome());
});

function panel() {
  return render(<AgentHubPanel sessionId="s1" labels={labels} onSelect={vi.fn()} onOpenSession={vi.fn()} />);
}

describe("AgentHubPanel", () => {
  it("renders Core's agent tree, task leases and the live output channel", async () => {
    panel();
    expect(await screen.findByRole("button", { name: /agent/ })).toBeInTheDocument();
    expect(screen.getByText(/running · test\/a · bash/)).toBeInTheDocument();
    const leases = screen.getByRole("region", { name: labels.hubLeases });
    expect(within(leases).getByText("t1")).toBeInTheDocument();
    expect(within(leases).getByText("c1")).toBeInTheDocument();
    expect(screen.getByRole("status", { name: "" })).toBeInTheDocument();
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenCalled());
  });

  it("resumes the live stream from the cursor of the view it rendered", async () => {
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenCalledWith("s1", 12));
    expect(mocks.startHubEvents).not.toHaveBeenCalledWith("s1", 0);
  });

  it("re-reads the view when a run stops outside a Hub command", async () => {
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await screen.findByText(labels.hubLive);
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: 13, events: [event(13, "run.stopped", { reason: "completed" })] });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("re-reads the view after an action it sent outside the command plane", async () => {
    const user = userEvent.setup();
    mocks.sendWorkerMessage.mockResolvedValue({ seq: 2, rootId: "s1", senderId: "s1", recipientId: "c1", id: "m2", body: "go", createdAt: "2026-11-11T00:00:00Z" });
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await screen.findByText(labels.hubLive);
    await user.selectOptions(screen.getByLabelText(labels.hubRecipient), "c1");
    await user.type(screen.getByLabelText(labels.hubBody), "go");
    const before = mocks.hubView.mock.calls.length;
    await user.click(screen.getByRole("button", { name: labels.hubSend }));
    await waitFor(() => expect(mocks.sendWorkerMessage).toHaveBeenCalled());
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("falls back to the view when the stream ends and reconnects from its cursor", async () => {
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await screen.findByText(labels.hubLive);
    emit({ sessionId: "s1", cursor: 40, events: [event(40, "tool.end")] });
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(1));
    const before = mocks.hubView.mock.calls.length;
    emit({ sessionId: "s1", cursor: 40, events: [], closed: true, error: "the runtime closed the event stream" });
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", 40));
    expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before);
    expect(await screen.findByText(labels.hubLive)).toBeInTheDocument();
  });

  it("says why the stream ended when it cannot reconnect", async () => {
    mocks.startHubEvents.mockResolvedValueOnce(true).mockRejectedValue(new Error("no workspace is open"));
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await screen.findByText(labels.hubLive);
    emit({ sessionId: "s1", cursor: 40, events: [event(40, "tool.end")] });
    emit({ sessionId: "s1", cursor: 40, events: [], closed: true, error: "the runtime closed the event stream" });
    await waitFor(() => expect(mocks.startHubEvents).toHaveBeenLastCalledWith("s1", 40));
    expect(await screen.findByText(/the runtime closed the event stream/)).toBeInTheDocument();
    expect(await screen.findByText(/no workspace is open/)).toBeInTheDocument();
    expect(screen.getByText(labels.hubStreamOff)).toBeInTheDocument();
  });

  it("sends pause as a Hub command carrying the revision the view was read at", async () => {
    const user = userEvent.setup();
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await user.click(screen.getByRole("button", { name: labels.hubPause }));
    expect(mocks.controlHub).toHaveBeenCalledWith(expect.objectContaining({
      sessionId: "s1", verb: "pause", expectedRevision: 7, commandId: expect.any(String),
    }));
  });

  it("shows the stale-revision refusal without pretending the command ran", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "rejected", code: "stale_revision", error: "hub command is stale" }));
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await user.click(screen.getByRole("button", { name: labels.hubPause }));
    expect(await screen.findByText(labels.hubCommandStale)).toBeInTheDocument();
  });

  it("queues a steer and marks it applied from Core's steer events", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "accepted", verb: "steer", note: "steer queued" }));
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await user.type(screen.getByLabelText(labels.hubSteer), "fix the rollback");
    await user.click(screen.getByRole("button", { name: labels.hubSteerSend }));
    await waitFor(() => expect(screen.getByText(labels.hubSteerQueued)).toBeInTheDocument());
    const command = mocks.controlHub.mock.calls.at(-1)?.[0];
    expect(command).toMatchObject({ verb: "steer", args: { text: "fix the rollback" }, expectedRevision: 7 });

    emit({ sessionId: "s1", cursor: 21, events: [event(20, "agent.steer.queued", { commandId: command.commandId, steerSeq: 1 })] });
    emit({ sessionId: "s1", cursor: 22, events: [event(21, "agent.steer.applied", { commandId: command.commandId, steerSeq: 1 })] });
    expect(await screen.findByText(labels.hubSteerApplied)).toBeInTheDocument();
    expect(screen.getByText("fix the rollback")).toBeInTheDocument();
  });

  it("treats a steer Core ran without recording its outcome as sent and re-reads the view", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "accepted", verb: "steer", code: "unrecorded", error: "hub command ran but its outcome was not recorded" }));
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await screen.findByText(labels.hubLive);
    await user.type(screen.getByLabelText(labels.hubSteer), "fix the rollback");
    const before = mocks.hubView.mock.calls.length;
    await user.click(screen.getByRole("button", { name: labels.hubSteerSend }));
    expect(await screen.findByText(labels.hubCommandUnrecorded)).toBeInTheDocument();
    expect(screen.getByLabelText(labels.hubSteer)).toHaveValue("");
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("does not resend a command whose first execution has no recorded outcome", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "pending", code: "pending", error: "hub command outcome is not recorded yet" }));
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await screen.findByText(labels.hubLive);
    const before = mocks.hubView.mock.calls.length;
    await user.click(screen.getByRole("button", { name: labels.hubPause }));
    expect(await screen.findByText(labels.hubCommandPending)).toBeInTheDocument();
    expect(mocks.controlHub).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(mocks.hubView.mock.calls.length).toBeGreaterThan(before));
  });

  it("hands off with a target session and a note", async () => {
    const user = userEvent.setup();
    mocks.controlHub.mockResolvedValue(outcome({ status: "accepted", verb: "handoff", target: "c1", note: "handoff started" }));
    panel();
    await screen.findByRole("button", { name: /agent/ });
    await user.selectOptions(screen.getByLabelText(labels.hubHandoffTarget), "c1");
    await user.type(screen.getByLabelText(labels.hubHandoffNote), "continue in the worktree");
    await user.click(screen.getByRole("button", { name: labels.hubHandoffSend }));
    expect(mocks.controlHub).toHaveBeenCalledWith(expect.objectContaining({
      verb: "handoff", args: expect.objectContaining({ target: "c1", note: "continue in the worktree" }),
    }));
    expect(await screen.findByText("Handed off to c1")).toBeInTheDocument();
  });

  it("shows the repaired gap when Core's live buffer dropped deliveries", async () => {
    panel();
    await screen.findByRole("button", { name: /agent/ });
    emit({ sessionId: "s1", events: [], cursor: 30, gap: { from: 13, to: 18, lost: 4 }, repaired: true });
    expect(await screen.findByText(/dropped 4 events/)).toBeInTheDocument();
    expect(screen.getByText(/Resumed from the cursor/)).toBeInTheDocument();
  });

  it("shows worker message delivery state", async () => {
    const message: WorkerMessage = {
      seq: 1, rootId: "s1", senderId: "s1", recipientId: "c1", id: "m1", body: "look here",
      createdAt: "2026-11-11T00:00:00Z", delivery: "acked", ackedAt: "2026-11-11T00:01:00Z",
    };
    mocks.workerMessages.mockResolvedValue({ messages: [message], cursor: 1, hasMore: false });
    panel();
    await screen.findByRole("button", { name: /agent/ });
    expect(await screen.findByText(labels.hubDeliveryAcked)).toBeInTheDocument();
    expect(screen.getByText("look here")).toBeInTheDocument();
  });
});
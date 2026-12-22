import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { needsYouEntries, sessionEntries } from "../../components/sessions/sessions-model";
import { useGateApprovals } from "../../components/sessions/useGateApprovals";
import { copy } from "../../lib/i18n/app-copy";
import type { Session, WorkflowGateSummary, WorkflowSummary } from "../../types";
import { PulseInbox } from "./PulseInbox";

const mocks = vi.hoisted(() => ({ workflowSummary: vi.fn(), approveWorkflowGate: vi.fn(), startAgent: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;
const at = (minute: number) => new Date(Date.UTC(2026, 10, 1, 0, minute)).toISOString();
const session = (id: string, minute: number, overrides: Partial<Session> = {}): Session =>
  ({ id, createdAt: at(minute), updatedAt: at(minute), status: "waiting_gate", goal: `Goal ${id}`, ...overrides });
const gate = (id: string, title = id): WorkflowGateSummary => ({ id, type: "human", title, description: "" });
const summary = (pendingGates: WorkflowGateSummary[]): WorkflowSummary => ({
  id: "wf", title: "wf", currentAction: "", currentTitle: "", terminal: false, status: "waiting_gate", canFinish: false, pendingGates, revision: "tv1",
});
const deferred = <T,>() => {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
};

type HarnessProps = { onOpen?: () => void; onClose?: () => void; returnFocus?: () => void };
// Core's state as the app holds it; a test moves it on as Core would.
let setSessions: (next: Session[]) => void = () => {};

function Harness({ sessions: initial, anchor, onOpen = vi.fn(), onClose = vi.fn(), returnFocus = vi.fn() }: HarnessProps & { sessions: Session[]; anchor: HTMLElement }) {
  const [sessions, set] = useState(initial);
  setSessions = set;
  const all = sessionEntries(sessions, new Set());
  const entries = needsYouEntries(all);
  const gates = useGateApprovals(entries, () => ({ policy: "workspace", maxSteps: 7 }));
  return (
    <PulseInbox
      anchor={anchor}
      entries={entries}
      titles={new Map(all.map((entry) => [entry.session.id, entry.title]))}
      workspace="/repo"
      labels={labels}
      locale="en"
      gates={gates}
      onOpen={onOpen}
      onShowAll={vi.fn()}
      onClose={onClose}
      returnFocus={returnFocus}
    />
  );
}

function setup(sessions: Session[], props: HarnessProps = {}) {
  const anchor = document.createElement("button");
  anchor.textContent = "badge";
  document.body.append(anchor);
  const view = render(<Harness sessions={sessions} anchor={anchor} {...props} />);
  return { anchor, setSessions, ...view };
}

const inbox = () => screen.getByRole("dialog", { name: labels.attentionThreads });
const rowTitles = () => within(inbox()).queryAllByRole("listitem").map((item) => item.querySelector(".brief-row")!.getAttribute("title"));

describe("PulseInbox", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    document.body.innerHTML = "";
  });

  it("lists what needs you in the Pulse's order: approval, failed, interrupted; newest first within each", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([]));
    setup([
      session("int", 9, { status: "interrupted" }),
      session("fail-old", 1, { status: "failed" }),
      session("gate-old", 2),
      session("fail-new", 8, { status: "failed" }),
      session("gate-new", 5),
      session("done", 10, { status: "completed" }),
    ]);
    expect(rowTitles()).toEqual(["Goal gate-new", "Goal gate-old", "Goal fail-new", "Goal fail-old", "Goal int"]);
    // The first row has the focus as the list opens.
    expect(document.activeElement).toBe(within(inbox()).getAllByRole("listitem")[0].querySelector(".brief-row"));
  });

  it("approves a gate and continues the run, with the settings of the row; the row fades and then leaves", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([gate("g1", "Review the plan")]));
    const approval = deferred<WorkflowSummary>();
    mocks.approveWorkflowGate.mockReturnValue(approval.promise);
    mocks.startAgent.mockResolvedValue({});
    const { setSessions } = setup([session("s1", 3), session("f1", 2, { status: "failed" })]);

    const button = await screen.findByRole("button", { name: "Approve and continue: Review the plan" });
    expect(within(inbox()).getAllByRole("listitem")[0]).toHaveTextContent("Review the plan");
    await userEvent.click(button);
    // Busy, and still focusable: the focus does not fall to the page while Core is asked.
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveTextContent(labels.gateApproving);
    expect(document.activeElement).toBe(button);
    await userEvent.click(button);
    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(1);

    await act(async () => approval.resolve(summary([])));
    expect(mocks.approveWorkflowGate).toHaveBeenCalledWith("s1", "g1", summary([gate("g1", "Review the plan")]));
    expect(mocks.startAgent).toHaveBeenCalledWith("s1", { policy: "workspace", maxSteps: 7 });
    await waitFor(() => expect(button.closest("li")).toHaveClass("is-leaving"));
    // The approved gate keeps its name while the row fades.
    expect(button.closest("li")).toHaveTextContent("Review the plan");

    // Core's state moves the session on: the row leaves, and the focus goes to the row in its place.
    act(() => setSessions([session("s1", 4, { status: "running" }), session("f1", 2, { status: "failed" })]));
    expect(rowTitles()).toEqual(["Goal f1"]);
    expect(document.activeElement).toBe(within(inbox()).getByRole("listitem").querySelector(".brief-row"));
  });

  it("with another human gate after it, approves without continuing and names the next gate", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([gate("g1", "First"), gate("g2", "Second")]));
    mocks.approveWorkflowGate.mockResolvedValue(summary([gate("g2", "Second")]));
    setup([session("s1", 3)]);

    const item = () => within(inbox()).getByRole("listitem");
    await waitFor(() => expect(item()).toHaveTextContent("1 more to approve"));
    await userEvent.click(within(item()).getByRole("button", { name: "Approve: First" }));
    await within(item()).findByRole("button", { name: "Approve and continue: Second" });
    expect(item()).not.toHaveClass("is-leaving");
    expect(mocks.startAgent).not.toHaveBeenCalled();
  });

  it("says why an approval failed, once, and gives the button back", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([gate("g1", "Review")]));
    mocks.approveWorkflowGate.mockRejectedValue("gate is not pending");
    setup([session("s1", 3)]);

    await userEvent.click(await screen.findByRole("button", { name: "Approve and continue: Review" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Approval failed: gate is not pending");
    expect(screen.getByRole("button", { name: "Approve and continue: Review" })).toHaveAttribute("aria-disabled", "false");
    expect(mocks.startAgent).not.toHaveBeenCalled();
    // Nothing was recorded: the row reads Core's summary again, so the next attempt names its state.
    await waitFor(() => expect(mocks.workflowSummary).toHaveBeenCalledTimes(2));
  });

  it("approves the next attempt from the summary read after a refusal", async () => {
    const before = { ...summary([gate("g1", "Review")]), revision: "tv1" };
    const after = { ...summary([gate("g1", "Review")]), revision: "tv2" };
    mocks.workflowSummary.mockResolvedValueOnce(before).mockResolvedValue(after);
    mocks.approveWorkflowGate.mockRejectedValueOnce("PRECONDITION_FAILED: ").mockResolvedValue(summary([gate("g2", "Next")]));
    setup([session("s1", 3)]);

    await userEvent.click(await screen.findByRole("button", { name: "Approve and continue: Review" }));
    await screen.findByRole("alert");
    await waitFor(() => expect(mocks.workflowSummary).toHaveBeenCalledTimes(2));
    await userEvent.click(screen.getByRole("button", { name: "Approve and continue: Review" }));
    expect(mocks.approveWorkflowGate).toHaveBeenNthCalledWith(1, "s1", "g1", before);
    expect(mocks.approveWorkflowGate).toHaveBeenNthCalledWith(2, "s1", "g1", after);
  });

  it("after an approval that stands but a Start that failed, says so and offers nothing more to approve", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([gate("g1", "Review")]));
    mocks.approveWorkflowGate.mockResolvedValue(summary([]));
    mocks.startAgent.mockRejectedValue("run lock held");
    setup([session("s1", 3)]);

    await userEvent.click(await screen.findByRole("button", { name: "Approve and continue: Review" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Approved, but the run did not continue: run lock held");
    expect(within(inbox()).queryByRole("button", { name: /^Approve/ })).toBeNull();
    // The focus stays in the list, on the row whose button went.
    expect(document.activeElement).toBe(within(inbox()).getByRole("listitem").querySelector(".brief-row"));
  });

  // HB-D07: the Start's answer and its receipt were both lost after the approval stood.
  it("after an approval that stands but a Start whose outcome is unknown, says the run may have started and re-reads", async () => {
    // Core's summary after the approval stood lists no gate.
    mocks.workflowSummary.mockResolvedValueOnce(summary([gate("g1", "Review")])).mockResolvedValue(summary([]));
    mocks.approveWorkflowGate.mockResolvedValue(summary([]));
    mocks.startAgent.mockRejectedValue("Error: start outcome unknown: the run may have started; Core's state is read again");
    setup([session("s1", 3)]);

    await userEvent.click(await screen.findByRole("button", { name: "Approve and continue: Review" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(labels.gateStartUnknown);
    expect(screen.getByRole("alert")).not.toHaveTextContent("did not continue");
    await waitFor(() => expect(mocks.workflowSummary).toHaveBeenCalledTimes(2));
    expect(mocks.approveWorkflowGate).toHaveBeenCalledTimes(1);
    expect(mocks.startAgent).toHaveBeenCalledTimes(1);
    expect(within(inbox()).queryByRole("button", { name: /^Approve/ })).toBeNull();
  });

  it("offers no approval when the gate cannot be read; the row still opens the session", async () => {
    mocks.workflowSummary.mockRejectedValue(new Error("offline"));
    const onOpen = vi.fn();
    const onClose = vi.fn();
    setup([session("s1", 3)], { onOpen, onClose });
    await waitFor(() => expect(mocks.workflowSummary).toHaveBeenCalledWith("s1"));
    expect(within(inbox()).queryByRole("button", { name: /^Approve/ })).toBeNull();
    await userEvent.click(within(inbox()).getByRole("button", { name: /Goal s1/ }));
    expect(onClose).toHaveBeenCalled();
    expect(onOpen).toHaveBeenCalledWith("s1");
  });

  it("closes on Escape, then hands the focus back once the list is gone", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([]));
    const onClose = vi.fn();
    const returnFocus = vi.fn();
    setup([session("s1", 3)], { onClose, returnFocus });
    await userEvent.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(returnFocus).not.toHaveBeenCalled();
    await waitFor(() => expect(returnFocus).toHaveBeenCalledTimes(1));
  });

  it("a run that stops at a later human gate is a fresh decision, not the approval's row on its way out", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([gate("g1", "First gate")]));
    mocks.approveWorkflowGate.mockResolvedValue(summary([]));
    mocks.startAgent.mockResolvedValue({});
    const { setSessions } = setup([session("s1", 3)]);
    const item = () => within(inbox()).getByRole("listitem");
    await userEvent.click(await screen.findByRole("button", { name: "Approve and continue: First gate" }));
    await waitFor(() => expect(item()).toHaveClass("is-leaving"));

    // Core carried the run on and it stopped at the next human gate; the app's state moves on, and it
    // may never have seen the session as running in between (the gate is checked before a request).
    mocks.workflowSummary.mockResolvedValue(summary([gate("g2", "Second gate")]));
    await act(async () => setSessions([session("s1", 9)]));
    await waitFor(() => expect(item()).not.toHaveClass("is-leaving"));
    expect(await within(item()).findByRole("button", { name: "Approve and continue: Second gate" })).toBeVisible();
    expect(item()).toHaveTextContent("Second gate");
    expect(item()).not.toHaveTextContent("First gate");
  });

  it("drops the failure of an earlier gate when the session stops at another one", async () => {
    mocks.workflowSummary.mockResolvedValue(summary([gate("g1", "First gate")]));
    mocks.approveWorkflowGate.mockResolvedValue(summary([]));
    mocks.startAgent.mockRejectedValue("run lock held");
    const { setSessions } = setup([session("s1", 3)]);
    const item = () => within(inbox()).getByRole("listitem");
    await userEvent.click(await screen.findByRole("button", { name: "Approve and continue: First gate" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Approved, but the run did not continue: run lock held");

    // The person started the run from the session page; it stopped at another gate.
    mocks.workflowSummary.mockResolvedValue(summary([gate("g2", "Second gate")]));
    await act(async () => setSessions([session("s1", 9)]));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(await within(item()).findByRole("button", { name: "Approve and continue: Second gate" })).toBeVisible();
  });
});

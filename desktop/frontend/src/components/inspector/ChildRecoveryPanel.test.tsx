import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { RecoveryCapabilities, RecoveryObservation, RecoverySubject } from "../../types";
import { ChildRecoveryEvidence } from "./ChildRecoveryEvidence";
import { ChildRecoveryPanel } from "./ChildRecoveryPanel";

const reads = vi.hoisted(() => ({
  recoveryChildCapabilityStatus: vi.fn(), recoveryChildPlan: vi.fn(), recoveryChildEffects: vi.fn(),
  recoveryChildInspections: vi.fn(), recoveryChildInspection: vi.fn(), recoveryChildReadObservation: vi.fn(), recoveryChildDecision: vi.fn(),
}));
const writes = vi.hoisted(() => ({
  recoveryChildInspect: vi.fn(), recoveryChildReview: vi.fn(), recoveryChildReconcile: vi.fn(),
  recoveryChildAuthorize: vi.fn(), recoveryChildRecover: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: { ...reads, ...writes } }));

const labels = copy.en.childRecovery;
const status = { name: "recovery.native-child.recover.v1", supported: false, available: false, permitted: false, reason: "HP-P2: requires local daemon host" };
const capabilities: RecoveryCapabilities = {
  transport: "embedded", inspect: status, review: status, reconcile: status,
  authorize: { ...status, reason: "Authorization not granted" }, recover: status,
};
const subject: RecoverySubject = {
  scope: { workspaceId: "ws_opaque", sessionId: "child" },
  parentId: "parent", runId: "run", runEpoch: "9007199254740993", subjectRevision: "revision",
};
const record: RecoveryObservation = {
  recordId: "record", executionId: "effect", kind: "inspection", observation: "drift",
  reason: "needs_repair", decision: "blocked", inspectorVersion: 1, createdAt: "2026-12-18T00:00:00Z", evidenceDigest: "sha256:evidence",
};

async function openPanel() {
  render(<ChildRecoveryPanel generation={7} parentId="parent" childId="child" labels={labels} />);
  fireEvent.click(screen.getByText(labels.title));
  return screen.findByText(labels.embedded);
}

beforeEach(() => {
  vi.resetAllMocks();
  reads.recoveryChildCapabilityStatus.mockResolvedValue(capabilities);
  reads.recoveryChildPlan.mockResolvedValue({ entries: [] });
});

describe("Child recovery", () => {
  it("keeps all mutation actions separately visible and disabled, and never reissues a command", async () => {
    await openPanel();
    for (const name of Object.values(labels.actions)) {
      const button = screen.getByRole("button", { name });
      expect(button).toBeDisabled();
      expect(button).toHaveAccessibleDescription(new RegExp(labels.embedded));
      fireEvent.click(button);
    }
    expect(screen.getByRole("button", { name: labels.actions.authorize })).toHaveAccessibleDescription(/Authorization not granted/);
    expect(screen.getByRole("button", { name: labels.actions.recover })).toHaveAccessibleDescription(/requires local daemon host/);

    reads.recoveryChildDecision.mockRejectedValue(new Error("read unavailable"));
    const lookup = screen.getByRole("form", { name: labels.decision });
    fireEvent.change(within(lookup).getByLabelText(labels.namespace), { target: { value: "namespace" } });
    fireEvent.change(within(lookup).getByLabelText(labels.commandId), { target: { value: "original-command" } });
    fireEvent.submit(lookup);
    expect(await screen.findByRole("alert")).toHaveTextContent("read unavailable");
    expect(reads.recoveryChildDecision).toHaveBeenCalledExactlyOnceWith(7, "parent", "child", {
      commandNamespace: "namespace", commandId: "original-command",
    });
    await act(async () => fireEvent.click(screen.getByRole("button", { name: labels.refresh })));
    expect(reads.recoveryChildDecision).toHaveBeenCalledTimes(1);
    for (const command of Object.values(writes)) expect(command).not.toHaveBeenCalled();
  });

  it("follows parent plan pages, reads evidence with the Host's exact subject, and only reads a record on selection", async () => {
    reads.recoveryChildPlan.mockResolvedValueOnce({ entries: [], next: "next-plan" })
      .mockResolvedValueOnce({ entries: [{ childId: "child", subject, reason: "requires_inspection_or_repair", faultRecoveriesRemaining: 0 }] });
    reads.recoveryChildEffects.mockResolvedValueOnce({ effects: [], next: "next-effect" })
      .mockResolvedValueOnce({ effects: [{ executionId: "effect", tool: "example-tool", current: { reviewSatisfied: false } }] });
    reads.recoveryChildInspections.mockResolvedValue({ records: [record] });
    reads.recoveryChildInspection.mockResolvedValue({ record, current: { reviewSatisfied: true } });
    reads.recoveryChildReadObservation.mockResolvedValue({ observation: "unavailable", reason: "stale" });

    await openPanel();
    expect(await screen.findByText(labels.openRecord)).toBeInTheDocument();
    expect(reads.recoveryChildInspection).not.toHaveBeenCalled();
    expect(reads.recoveryChildPlan).toHaveBeenNthCalledWith(2, 7, "parent", "next-plan");
    expect(reads.recoveryChildInspections).toHaveBeenCalledWith(7, subject, "");
    expect(screen.getByText(`${labels.faultRemaining}: 0`)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: labels.more }));
    expect(await screen.findByText("example-tool")).toBeInTheDocument();
    expect(reads.recoveryChildEffects).toHaveBeenLastCalledWith(7, subject, "next-effect");
    fireEvent.click(screen.getByRole("button", { name: labels.openRecord }));
    expect(await screen.findByText(labels.reviewSatisfied)).toBeInTheDocument();
    expect(reads.recoveryChildInspection).toHaveBeenCalledWith(7, subject, "record");

    const lookup = screen.getByRole("form", { name: labels.readObservation });
    fireEvent.change(within(lookup).getByLabelText(labels.requestId), { target: { value: "request" } });
    fireEvent.change(within(lookup).getByLabelText(labels.toolCallId), { target: { value: "call" } });
    fireEvent.submit(lookup);
    await waitFor(() => expect(within(lookup).getByText("unavailable: stale")).toBeInTheDocument());
    expect(reads.recoveryChildReadObservation).toHaveBeenCalledWith(7, subject, "request", "call");
  });

  // NEON-SUBWP2-N02: the panel resets itself; no parent key is needed when its props move on.
  it("starts over for another child, parent or generation passed as props, with no outer key", async () => {
    const other: RecoverySubject = { ...subject, scope: { ...subject.scope, sessionId: "other" } };
    reads.recoveryChildPlan.mockImplementation(async (_generation: number, _parent: string) => ({
      entries: [{ childId: "child", subject, reason: "requires_inspection_or_repair" }, { childId: "other", subject: other, reason: "requires_inspection_or_repair" }],
    }));
    reads.recoveryChildEffects.mockImplementation(async (_generation: number, which: RecoverySubject, cursor: string) => (
      which.scope.sessionId === "child" && !cursor ? { effects: [], next: "next-effect" }
        : { effects: [{ executionId: `effect-${which.scope.sessionId}`, tool: `tool-${which.scope.sessionId}`, current: { reviewSatisfied: false } }] }
    ));
    reads.recoveryChildInspections.mockResolvedValue({ records: [record] });
    reads.recoveryChildInspection.mockResolvedValue({ record, current: { reviewSatisfied: true } });
    reads.recoveryChildDecision.mockResolvedValue({ state: "unknown" });

    const view = render(<ChildRecoveryPanel generation={7} parentId="parent" childId="child" labels={labels} />);
    fireEvent.click(screen.getByText(labels.title));
    fireEvent.click(await screen.findByRole("button", { name: labels.more }));
    expect(await screen.findByText("tool-child")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: labels.openRecord }));
    expect(await screen.findByText(labels.reviewSatisfied)).toBeInTheDocument();
    const decision = screen.getByRole("form", { name: labels.decision });
    fireEvent.change(within(decision).getByLabelText(labels.namespace), { target: { value: "namespace" } });
    fireEvent.change(within(decision).getByLabelText(labels.commandId), { target: { value: "command" } });
    fireEvent.submit(decision);
    expect(await screen.findByText(labels.decisionUnknown)).toBeInTheDocument();

    view.rerender(<ChildRecoveryPanel generation={7} parentId="parent" childId="other" labels={labels} />);
    expect(await screen.findByText("tool-other")).toBeInTheDocument();
    expect(screen.queryByText("tool-child")).toBeNull();
    expect(screen.queryByText(labels.reviewSatisfied)).toBeNull();
    expect(screen.queryByText(labels.decisionUnknown)).toBeNull();
    expect(within(screen.getByRole("form", { name: labels.decision })).getByLabelText(labels.commandId)).toHaveValue("");
    expect(reads.recoveryChildEffects).toHaveBeenLastCalledWith(7, other, "");

    reads.recoveryChildEffects.mockClear();
    view.rerender(<ChildRecoveryPanel generation={8} parentId="parent" childId="other" labels={labels} />);
    await waitFor(() => expect(reads.recoveryChildEffects).toHaveBeenCalledWith(8, other, ""));
    expect(reads.recoveryChildPlan).toHaveBeenLastCalledWith(8, "parent", "");
    expect(reads.recoveryChildCapabilityStatus).toHaveBeenLastCalledWith(8);
  });

  it("drops the older child's late plan answer after the props move on", async () => {
    let answer!: (page: { entries: unknown[] }) => void;
    reads.recoveryChildPlan.mockImplementationOnce(() => new Promise((done) => { answer = done; }))
      .mockResolvedValue({ entries: [] });
    const view = render(<ChildRecoveryPanel generation={7} parentId="parent" childId="child" labels={labels} />);
    fireEvent.click(screen.getByText(labels.title));
    await waitFor(() => expect(reads.recoveryChildPlan).toHaveBeenCalledWith(7, "parent", ""));
    view.rerender(<ChildRecoveryPanel generation={7} parentId="parent-b" childId="child-b" labels={labels} />);
    expect(await screen.findByText(labels.noPlan)).toBeInTheDocument();
    await act(async () => answer({ entries: [{ childId: "child", subject, reason: "requires_inspection_or_repair", faultRecoveriesRemaining: 2 }] }));
    expect(screen.getByText(labels.noPlan)).toBeInTheDocument();
    expect(screen.queryByText(`${labels.faultRemaining}: 2`)).toBeNull();
    expect(reads.recoveryChildEffects).not.toHaveBeenCalled();
  });

  it("clears evidence pages and the selected record when only the subject revision changes", async () => {
    reads.recoveryChildEffects.mockImplementation(async (_generation: number, which: RecoverySubject, cursor: string) => (
      !cursor ? { effects: [], next: "next-effect" }
        : { effects: [{ executionId: "effect", tool: `tool-${which.subjectRevision}`, current: { reviewSatisfied: false } }] }
    ));
    reads.recoveryChildInspections.mockResolvedValue({ records: [record] });
    reads.recoveryChildInspection.mockResolvedValue({ record, current: { reviewSatisfied: true } });

    const view = render(<ChildRecoveryEvidence generation={7} subject={subject} labels={labels} />);
    fireEvent.click(await screen.findByRole("button", { name: labels.more }));
    expect(await screen.findByText("tool-revision")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: labels.openRecord }));
    expect(await screen.findByText(labels.reviewSatisfied)).toBeInTheDocument();

    const revised = { ...subject, subjectRevision: "revision-2" };
    view.rerender(<ChildRecoveryEvidence generation={7} subject={revised} labels={labels} />);
    expect(await screen.findByRole("button", { name: labels.more })).toBeInTheDocument();
    expect(screen.queryByText("tool-revision")).toBeNull();
    expect(screen.queryByText(labels.reviewSatisfied)).toBeNull();
    expect(reads.recoveryChildEffects).toHaveBeenLastCalledWith(7, revised, "");
    expect(reads.recoveryChildInspections).toHaveBeenLastCalledWith(7, revised, "");
  });
});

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
  recoveryChildInspectCommand: vi.fn(), recoveryChildReviewCommand: vi.fn(), recoveryChildReconcileCommand: vi.fn(),
  recoveryChildAuthorizeCommand: vi.fn(), recoveryChildRecoverCommand: vi.fn(),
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
  return waitFor(() => expect(screen.getByRole("button", { name: labels.refresh })).toBeInTheDocument());
}

beforeEach(() => {
  vi.resetAllMocks();
  reads.recoveryChildCapabilityStatus.mockResolvedValue(capabilities);
  reads.recoveryChildPlan.mockResolvedValue({ entries: [{ childId: "child", subject, reason: "candidate" }] });
  reads.recoveryChildEffects.mockResolvedValue({ effects: [] });
  reads.recoveryChildInspections.mockResolvedValue({ records: [] });
    for (const command of Object.values(writes)) command.mockResolvedValue({ result: { ok: true }, receipt: { commandNamespace: "ns", commandId: "id", phase: "settled", outcome: "succeeded", durability: "durable" } });
});

describe("Child recovery", () => {
  it("keeps recovery actions separate and sends inspection identity from the selected effect", async () => {
    const daemonCapabilities: RecoveryCapabilities = { transport: "daemon", commandNamespace: "gns_daemon", inspect: { ...status, supported: true, available: true, permitted: true }, review: { ...status, supported: true, available: true, permitted: true }, reconcile: { ...status, supported: true, available: true, permitted: true }, authorize: { ...status, supported: true, available: true, permitted: true }, recover: { ...status, supported: true, available: true, permitted: true } };
    reads.recoveryChildCapabilityStatus.mockResolvedValue(daemonCapabilities);
    reads.recoveryChildPlan.mockResolvedValue({ entries: [{ childId: "child", subject, reason: "candidate" }] });
    reads.recoveryChildEffects.mockResolvedValue({ effects: [{ executionId: "effect-id", tool: "tool", current: { reviewSatisfied: false } }] });
    await openPanel();
    fireEvent.click(await screen.findByRole("button", { name: labels.actions.inspect }));
    await waitFor(() => expect(writes.recoveryChildInspectCommand).toHaveBeenCalledTimes(1));
    expect(writes.recoveryChildInspectCommand.mock.calls[0][2]).toEqual({ ...subject, executionId: "effect-id" });
    // The ref carries the namespace the daemon's handshake issued, never one the page made up.
    expect(writes.recoveryChildInspectCommand.mock.calls[0][1]).toEqual({ commandNamespace: "gns_daemon", commandId: expect.stringMatching(/^recovery-inspect-/) });
    expect(writes.recoveryChildReviewCommand).not.toHaveBeenCalled();
    expect(writes.recoveryChildReconcileCommand).not.toHaveBeenCalled();
    expect(writes.recoveryChildAuthorizeCommand).not.toHaveBeenCalled();
    expect(writes.recoveryChildRecoverCommand).not.toHaveBeenCalled();
  });

  it("sends exact review, authorize and recover request fields after user selections", async () => {
    const daemonCapabilities: RecoveryCapabilities = { transport: "daemon", commandNamespace: "gns_daemon", inspect: { ...status, supported: true, available: true, permitted: true }, review: { ...status, supported: true, available: true, permitted: true }, reconcile: { ...status, supported: true, available: true, permitted: true }, authorize: { ...status, supported: true, available: true, permitted: true }, recover: { ...status, supported: true, available: true, permitted: true } };
    reads.recoveryChildCapabilityStatus.mockResolvedValue(daemonCapabilities);
    reads.recoveryChildPlan.mockResolvedValue({ entries: [{ childId: "child", subject, reason: "candidate", worktreeDigest: "sha256:worktree" }] });
    reads.recoveryChildEffects.mockResolvedValue({ effects: [{ executionId: "effect-id", tool: "tool", current: { reviewSatisfied: false } }] });
    reads.recoveryChildInspections.mockResolvedValue({ records: [record] });
    reads.recoveryChildInspection.mockResolvedValue({ record, current: { latestReviewId: null, reviewSatisfied: false } });
    const authorizationRef = { commandNamespace: "auth-ns", commandId: "auth-id" };
    writes.recoveryChildAuthorizeCommand.mockResolvedValue({ result: { authorization: authorizationRef }, receipt: null });
    await openPanel();
    const reviewOpen = await screen.findByRole("button", { name: labels.actions.review });
    expect(screen.getByText("sha256:worktree").parentElement).toHaveTextContent(`${labels.worktreeDigestLabel}: sha256:worktree`);
    fireEvent.click(reviewOpen);
    await waitFor(() => expect(screen.getByLabelText(labels.dispositionLabel)).toBeInTheDocument());
    const disposition = screen.getByLabelText(labels.dispositionLabel);
    fireEvent.change(disposition, { target: { value: "request_repair" } });
    fireEvent.click(screen.getAllByRole("button", { name: labels.actions.review })[1]);
    await waitFor(() => expect(writes.recoveryChildReviewCommand).toHaveBeenCalledTimes(1));
    expect(writes.recoveryChildReviewCommand.mock.calls[0][2]).toEqual({ ...subject, executionId: "effect", inspectionId: "record", expectedEvidenceDigest: "sha256:evidence", expectedReviewId: null, disposition: "request_repair" });
    fireEvent.click(screen.getByRole("button", { name: labels.actions.authorize }));
    await waitFor(() => expect(writes.recoveryChildAuthorizeCommand).toHaveBeenCalledTimes(1));
    expect(writes.recoveryChildAuthorizeCommand.mock.calls[0][2]).toEqual({ ...subject, action: "resume", confirmWorktreeDigest: "" });
    await waitFor(() => expect(screen.getByRole("button", { name: labels.actions.recover })).toBeEnabled());
    fireEvent.change(screen.getByLabelText(labels.recoveryActionLabel), { target: { value: "restart" } });
    fireEvent.click(screen.getByRole("button", { name: labels.actions.recover }));
    await waitFor(() => expect(writes.recoveryChildRecoverCommand).toHaveBeenCalledTimes(1));
    expect(writes.recoveryChildRecoverCommand.mock.calls[0][2]).toEqual({ ...subject, action: "restart" });
  });

  it("offers no recovery write when the handshake gave no command namespace", async () => {
    const granted = { ...status, supported: true, available: true, permitted: true };
    reads.recoveryChildCapabilityStatus.mockResolvedValue({ transport: "daemon", inspect: granted, review: granted, reconcile: granted, authorize: granted, recover: granted });
    reads.recoveryChildEffects.mockResolvedValue({ effects: [{ executionId: "effect-id", tool: "tool", current: { reviewSatisfied: false } }] });
    await openPanel();
    const inspect = await screen.findByRole("button", { name: labels.actions.inspect });
    expect(inspect).toBeDisabled();
    fireEvent.click(inspect);
    for (const command of Object.values(writes)) expect(command).not.toHaveBeenCalled();
  });

  it("follows parent plan pages, reads evidence with the Host's exact subject, and only reads a record on selection", async () => {
    reads.recoveryChildCapabilityStatus.mockResolvedValue({ ...capabilities, transport: "embedded" });
    reads.recoveryChildEffects.mockImplementation(async (_generation: number, _which: RecoverySubject, cursor: string) => cursor ? { effects: [{ executionId: "effect", tool: "example-tool", current: { reviewSatisfied: false } }] } : { effects: [], next: "next-effect" });
    reads.recoveryChildPlan.mockResolvedValueOnce({ entries: [], next: "next-plan" })
      .mockResolvedValueOnce({ entries: [{ childId: "child", subject, reason: "requires_inspection_or_repair", faultRecoveriesRemaining: 0 }] });
    reads.recoveryChildInspections.mockResolvedValue({ records: [record] });
    reads.recoveryChildInspection.mockResolvedValue({ record, current: { reviewSatisfied: true } });
    reads.recoveryChildReadObservation.mockResolvedValue({ observation: "unavailable", reason: "stale" });

    await openPanel();
    expect(await screen.findByText(labels.openRecord)).toBeInTheDocument();
    expect(reads.recoveryChildInspection).not.toHaveBeenCalled();
    expect(reads.recoveryChildPlan).toHaveBeenNthCalledWith(2, 7, "parent", "next-plan");
    expect(reads.recoveryChildInspections).toHaveBeenCalledWith(7, subject, "");
    expect(screen.getByText(`${labels.faultRemaining}: 0`)).toBeInTheDocument();
    expect(screen.queryByText(labels.worktreeDigestLabel, { exact: false })).not.toBeInTheDocument();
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
    reads.recoveryChildCapabilityStatus.mockResolvedValue({ ...capabilities, transport: "embedded" });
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

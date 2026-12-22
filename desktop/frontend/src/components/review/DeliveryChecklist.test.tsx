import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { WorktreeHandoffPlan, WorktreeInspection } from "../../types";
import { DeliveryChecklist } from "./DeliveryChecklist";
import { useWorktreeHandoff } from "./useWorktreeHandoff";

const mocks = vi.hoisted(() => ({
  inspectSessionWorktree: vi.fn(),
  sessionGitStatus: vi.fn(),
  worktreeConflicts: vi.fn(),
  sessionChecks: vi.fn(),
  taskState: vi.fn(),
  worktreeHandoffPlan: vi.fn(),
  applySessionWorktree: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const inspection = (sessionId: string, dirtyFiles: string[] = []): WorktreeInspection => ({
  sessionId,
  role: "owner",
  exists: true,
  registered: true,
  branchExists: true,
  dirtyFiles,
});

const plan = (patch: Partial<WorktreeHandoffPlan> = {}): WorktreeHandoffPlan => ({
  sessionId: "s1",
  runtime: { kind: "worktree", path: "/wt/s1" },
  targetBranch: "main",
  commits: ["98ab42f6d1e05c3b7a2f4e8d9c1b0a7e6f5d4c3b"],
  sourceFiles: [],
  targetFiles: [],
  overlappingFiles: [],
  sourceDirty: false,
  targetDirty: false,
  canApply: true,
  ...patch,
});

function Harness({ sessionId }: { sessionId: string }) {
  const handoff = useWorktreeHandoff({ sessionId, runtimeKind: "worktree", revision: 0, agentRunning: false, appliedLabel: labels.handoffApplied, onAfterApply: async () => {} });
  return <DeliveryChecklist sessionId={sessionId} runtimeKind="worktree" revision={0} running={false} busy={false} handoff={handoff} labels={labels} />;
}

const row = (label: string) => screen.getByText(label).closest("li") as HTMLElement;

beforeEach(() => {
  for (const mock of Object.values(mocks)) mock.mockReset();
  mocks.inspectSessionWorktree.mockImplementation(async (id: string) => inspection(id));
  mocks.worktreeConflicts.mockResolvedValue({ conflicts: [], incomplete: false });
  mocks.sessionChecks.mockImplementation(async (id: string) => ({
    sessionId: id,
    env: { head: "abcdef1234567", dirtyHash: "", worktreeId: "" },
    checks: [{ spec: { id: "go-test", kind: "test", timeout: 1, required: true, source: "global" }, satisfied: true }],
  }));
  mocks.taskState.mockImplementation(async (id: string) => ({ sessionId: id, version: 1, pendingEdits: 0, state: { resolution: { state: "open" }, windowStartSeq: 0 }, obligations: [], readyForReview: false }));
  mocks.worktreeHandoffPlan.mockImplementation(async (id: string) => plan({ sessionId: id }));
});

describe("DeliveryChecklist", () => {
  // CP-F04: folded to its summary line the checklist gives the diff its room; Apply stays on that line,
  // and the choice holds for the next session the window shows.
  it("folds to its summary line with Apply on it, and stays folded for another session", async () => {
    const user = userEvent.setup();
    const { unmount } = render(<Harness sessionId="s1" />);
    const apply = await screen.findByRole("button", { name: labels.handoffApply });
    const list = document.querySelector<HTMLElement>(".delivery-list")!;
    expect(list.hidden).toBe(false);
    expect(row(labels.deliveryHandoff)).toContainElement(apply);

    await user.click(screen.getByRole("button", { name: labels.deliveryCollapse }));
    expect(list.hidden).toBe(true);
    expect(screen.getByRole("button", { name: labels.deliveryExpand })).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByText(labels.deliveryTitle).closest("header")).toContainElement(screen.getByRole("button", { name: labels.handoffApply }));

    unmount();
    render(<Harness sessionId="s2" />);
    await screen.findByRole("button", { name: labels.handoffApply });
    expect(document.querySelector<HTMLElement>(".delivery-list")!.hidden).toBe(true);
    await user.click(screen.getByRole("button", { name: labels.deliveryExpand }));
    expect(document.querySelector<HTMLElement>(".delivery-list")!.hidden).toBe(false);
  });

  it("shows another session as still reading, never with the previous one's conclusions, and drops a late reply", async () => {
    const first = deferred<WorktreeInspection>();
    const second = deferred<WorktreeInspection>();
    mocks.inspectSessionWorktree.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const { rerender } = render(<Harness sessionId="s1" />);
    await waitFor(() => expect(within(row(labels.deliveryConflicts)).getByText(labels.deliveryMet)).toBeInTheDocument());

    rerender(<Harness sessionId="s2" />);
    expect(within(row(labels.deliveryConflicts)).getByText(labels.deliveryLoading)).toBeInTheDocument();
    await act(async () => first.resolve(inspection("s1", ["a.go"])));
    expect(within(row(labels.deliveryCommitted)).getByText(labels.deliveryLoading)).toBeInTheDocument();
    expect(screen.queryByText("Uncommitted files: 1")).toBeNull();

    await act(async () => second.resolve(inspection("s2")));
    expect(within(row(labels.deliveryCommitted)).getByText(labels.deliveryCommittedClean)).toBeInTheDocument();
  });

  it("keeps this session's conclusion on screen while re-reading, and a failed re-read makes it unknown", async () => {
    const user = userEvent.setup();
    render(<Harness sessionId="s1" />);
    await waitFor(() => expect(within(row(labels.deliveryCommitted)).getByText(labels.deliveryMet)).toBeInTheDocument());

    const again = deferred<WorktreeInspection>();
    mocks.inspectSessionWorktree.mockReturnValueOnce(again.promise);
    await user.click(screen.getByRole("button", { name: labels.deliveryRefresh }));
    expect(within(row(labels.deliveryCommitted)).getByText(labels.deliveryMet)).toBeInTheDocument();

    await act(async () => again.reject("Error: git status failed"));
    const committed = row(labels.deliveryCommitted);
    expect(within(committed).getByText(labels.deliveryUnknown)).toBeInTheDocument();
    expect(committed).toHaveTextContent("Could not read: Error: git status failed");
  });

  it("writes a failed Apply on the handoff row without making the plan unknown", async () => {
    const user = userEvent.setup();
    mocks.applySessionWorktree.mockRejectedValue("Error: cherry-pick failed");
    render(<Harness sessionId="s1" />);
    const handoff = await waitFor(() => {
      const found = row(labels.deliveryHandoff);
      expect(within(found).getByText(labels.deliveryMet)).toBeInTheDocument();
      return found;
    });

    await user.click(within(handoff).getByRole("button", { name: labels.handoffApply }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: labels.handoffApply }));

    expect(await within(row(labels.deliveryHandoff)).findByRole("alert")).toHaveTextContent("Apply failed: Error: cherry-pick failed");
    expect(within(row(labels.deliveryHandoff)).getByText(labels.deliveryMet)).toBeInTheDocument();
  });

  it("offers Apply only while there are commits: disabled when blocked, absent when nothing is left to apply", async () => {
    mocks.worktreeHandoffPlan.mockImplementation(async (id: string) => plan({ sessionId: id, canApply: false, targetDirty: true }));
    const { unmount } = render(<Harness sessionId="s1" />);
    await waitFor(() => expect(within(row(labels.deliveryHandoff)).getByText(labels.deliveryUnmet)).toBeInTheDocument());
    expect(within(row(labels.deliveryHandoff)).getByRole("button", { name: labels.handoffApply })).toBeDisabled();
    unmount();

    mocks.worktreeHandoffPlan.mockImplementation(async (id: string) => plan({ sessionId: id, commits: [], canApply: false, blockedReason: "worktree has no commits to apply" }));
    render(<Harness sessionId="s1" />);
    await waitFor(() => expect(within(row(labels.deliveryHandoff)).getByText(labels.deliveryNa)).toBeInTheDocument());
    expect(within(row(labels.deliveryHandoff)).queryByRole("button", { name: labels.handoffApply })).toBeNull();
  });

  it("offers no Apply on a borrowed worktree, which Core never lets apply", async () => {
    mocks.inspectSessionWorktree.mockImplementation(async (id: string) => ({ ...inspection(id), role: "borrower", exists: false }));
    render(<Harness sessionId="s1" />);
    const handoff = await waitFor(() => {
      const found = row(labels.deliveryHandoff);
      expect(within(found).getByText(labels.deliveryNa)).toBeInTheDocument();
      return found;
    });
    expect(within(handoff).getByText(labels.deliveryBorrowed)).toBeInTheDocument();
    expect(within(handoff).queryByRole("button", { name: labels.handoffApply })).toBeNull();
  });

  it("opens the details of an unmet or unknown item by default and says which item a toggle opens", async () => {
    const user = userEvent.setup();
    mocks.worktreeConflicts.mockResolvedValue({ conflicts: [{ path: "shared.go", owners: [{ sessionId: "s1", kind: "worktree", path: "" }, { kind: "local", path: "" }] }], incomplete: true });
    render(<Harness sessionId="s1" />);
    await waitFor(() => expect(screen.getByText("shared.go")).toBeInTheDocument());

    const toggle = within(row(labels.deliveryConflicts)).getByRole("button", { name: `Hide details: ${labels.deliveryConflicts}` });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    await user.click(toggle);
    expect(screen.queryByText("shared.go")).toBeNull();

    // A met item with details keeps them closed until asked.
    expect(within(row(labels.deliveryChecks)).getByRole("button", { name: `Show details: ${labels.deliveryChecks}` })).toHaveAttribute("aria-expanded", "false");
  });
});

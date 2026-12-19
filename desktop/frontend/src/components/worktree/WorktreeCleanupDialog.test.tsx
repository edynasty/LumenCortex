import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { WorktreeInspection } from "../../types";
import { WorktreeCleanupDialog } from "./WorktreeCleanupDialog";

const mocks = vi.hoisted(() => ({
  inspectSessionWorktree: vi.fn(),
  removeSessionWorktree: vi.fn(),
  deleteSession: vi.fn(),
  getSession: vi.fn(),
  eventsHistory: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const dirty: WorktreeInspection = {
  sessionId: "s1",
  role: "owner",
  path: "/repo/.lumencortex-worktrees/s1",
  branch: "lumencortex/s1",
  exists: true,
  registered: true,
  branchExists: true,
  head: "head-1",
  statusDigest: "digest-1",
  dirtyFiles: ["draft.txt"],
};

describe("WorktreeCleanupDialog", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
  });

  it("shows what would be lost and offers no safe removal over uncommitted changes", async () => {
    mocks.inspectSessionWorktree.mockResolvedValue(dirty);
    render(<WorktreeCleanupDialog target={{ mode: "remove", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={vi.fn()} />);

    expect(await screen.findByText("draft.txt")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.worktreeRemoveSafe })).toBeNull();
    expect(screen.queryByRole("button", { name: labels.worktreeKeepBranch })).toBeNull();
    expect(screen.getByRole("button", { name: labels.worktreeDiscard })).toBeInTheDocument();
  });

  it.each(["cleanup_pending", "OUTCOME_UNKNOWN", "RECONCILIATION_REQUIRED"] as const)("reconciles %s without offering replay", async (code) => {
    const user = userEvent.setup();
    mocks.inspectSessionWorktree.mockResolvedValue(dirty);
    mocks.deleteSession.mockRejectedValue(new Error(`${code}: fixture`));
    const onCompleted = vi.fn();
    render(<WorktreeCleanupDialog target={{ mode: "delete", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);
    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    expect(await screen.findByText(labels.hostErrors[code])).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.deleteSessionDiscard })).not.toBeInTheDocument();
    expect(mocks.getSession).toHaveBeenCalledWith("s1");
    expect(mocks.eventsHistory).toHaveBeenCalledWith("s1", "", 1);
    expect(mocks.deleteSession).toHaveBeenCalledTimes(1);
    expect(onCompleted).not.toHaveBeenCalled();
  });

  it("requires a new inspection after local registration resolution", async () => {
    const user = userEvent.setup();
    mocks.inspectSessionWorktree.mockResolvedValue({ ...dirty, exists: false, dirtyFiles: [] });
    mocks.removeSessionWorktree.mockResolvedValue({ refusal: { code: "worktree_registration_pending" } });
    const onCompleted = vi.fn();
    render(<WorktreeCleanupDialog target={{ mode: "remove", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);
    await user.click(await screen.findByRole("button", { name: labels.worktreeRemoveSafe }));
    expect(await screen.findByText(labels.worktreeRegistrationPending)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: labels.worktreeRemoveSafe })).not.toBeInTheDocument();
    expect(mocks.removeSessionWorktree).toHaveBeenCalledTimes(1);
    expect(onCompleted).not.toHaveBeenCalled();
  });

  it("after a stale Embedded refusal, reads the Host witness and binds the next discard to it", async () => {
    const user = userEvent.setup();
    const fresh: WorktreeInspection = { ...dirty, statusDigest: "digest-2", dirtyFiles: ["draft.txt", "newer.txt"] };
    mocks.inspectSessionWorktree.mockResolvedValueOnce(dirty).mockResolvedValue(fresh);
    mocks.removeSessionWorktree
      .mockResolvedValueOnce({ refusal: { code: "stale", message: "changed", inspection: { ...dirty, statusDigest: "advisory-not-confirmed" } } })
      .mockResolvedValueOnce({ result: { action: "removed", discarded: true } });
    const onCompleted = vi.fn();
    render(<WorktreeCleanupDialog target={{ mode: "remove", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);

    await user.click(await screen.findByRole("button", { name: labels.worktreeDiscard }));
    expect(mocks.removeSessionWorktree).toHaveBeenLastCalledWith("s1", { discard: { expectHead: "head-1", expectStatusDigest: "digest-1" } });
    expect(await screen.findByText(labels.worktreeRefusalChanged)).toBeInTheDocument();
    expect(await screen.findByText("newer.txt")).toBeInTheDocument();
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(2);
    expect(onCompleted).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: labels.worktreeDiscard }));
    expect(mocks.removeSessionWorktree).toHaveBeenLastCalledWith("s1", { discard: { expectHead: "head-1", expectStatusDigest: "digest-2" } });
    expect(onCompleted).toHaveBeenCalledWith([]);
  });

  it("after the Host's generic refusal of a deletion, reads Core's state again and binds the next choice to it", async () => {
    const user = userEvent.setup();
    const fresh: WorktreeInspection = { ...dirty, statusDigest: "digest-2", dirtyFiles: ["draft.txt", "newer.txt"] };
    // Opening, the re-read before the delete (OPUS-R5-D01), the read after the refusal, the next re-read.
    mocks.inspectSessionWorktree.mockResolvedValueOnce(dirty).mockResolvedValueOnce(dirty).mockResolvedValue(fresh);
    mocks.deleteSession
      .mockResolvedValueOnce({ refusal: { code: "refused", message: "PRECONDITION_FAILED" } })
      .mockResolvedValueOnce({ result: { sessionId: "s1", worktree: { action: "removed", discarded: true }, deletedChildren: ["child-1"] } });
    const onCompleted = vi.fn();
    render(<WorktreeCleanupDialog target={{ mode: "delete", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);

    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    expect(await screen.findByText(labels.worktreeRefusalRefused)).toBeInTheDocument();
    expect(await screen.findByText("newer.txt")).toBeInTheDocument();
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(3);
    expect(onCompleted).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: labels.deleteSessionDiscard }));
    expect(mocks.deleteSession).toHaveBeenLastCalledWith("s1", { discard: { expectHead: "head-1", expectStatusDigest: "digest-2" } });
    expect(onCompleted).toHaveBeenCalledWith(["s1", "child-1"]);
  });

  // HB-D04: A's deletion is refused generically, A's re-inspection is slow; the dialog is closed and
  // opened for B, B's inspection answers, then A's. B shows and submits only its own inspection.
  it("never lets a late inspection of the previous session fill another session's dialog", async () => {
    const user = userEvent.setup();
    const b: WorktreeInspection = { ...dirty, sessionId: "s2", path: "/repo/.lumencortex-worktrees/s2", head: "head-b", statusDigest: "digest-b", dirtyFiles: ["b-only.txt"] };
    const lateA: WorktreeInspection = { ...dirty, statusDigest: "digest-a2", dirtyFiles: ["a-late.txt"] };
    const reinspectA = Promise.withResolvers<WorktreeInspection>();
    const inspectB = Promise.withResolvers<WorktreeInspection>();
    mocks.inspectSessionWorktree
      .mockResolvedValueOnce(dirty)
      .mockResolvedValueOnce(dirty)
      .mockReturnValueOnce(reinspectA.promise)
      .mockReturnValueOnce(inspectB.promise)
      .mockResolvedValueOnce(b);
    mocks.deleteSession
      .mockResolvedValueOnce({ refusal: { code: "refused", message: "PRECONDITION_FAILED" } })
      .mockResolvedValueOnce({ result: { sessionId: "s2", worktree: { action: "removed", discarded: true }, deletedChildren: [] } });
    const onCompleted = vi.fn();
    const view = render(<WorktreeCleanupDialog target={{ mode: "delete", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);
    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    expect(await screen.findByText(labels.worktreeRefusalRefused)).toBeInTheDocument();
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(3);

    view.rerender(<WorktreeCleanupDialog target={null} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);
    view.rerender(<WorktreeCleanupDialog target={{ mode: "delete", sessionId: "s2" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);
    await act(async () => { inspectB.resolve(b); });
    expect(await screen.findByText("b-only.txt")).toBeInTheDocument();
    await act(async () => { reinspectA.resolve(lateA); });
    expect(screen.queryByText("a-late.txt")).toBeNull();
    expect(screen.queryByText(labels.worktreeRefusalRefused)).toBeNull();

    await user.click(screen.getByRole("button", { name: labels.deleteSessionDiscard }));
    expect(mocks.deleteSession).toHaveBeenLastCalledWith("s2", { discard: { expectHead: "head-b", expectStatusDigest: "digest-b" } });
    expect(onCompleted).toHaveBeenCalledWith(["s2"]);
  });

  // OPUS-R5-D01: Core's inspection is read again immediately before every Delete; the backend accepts
  // the confirmation only when that read found the confirmed target unchanged.
  it("reads Core's inspection again before a delete, and deletes nothing when that read fails", async () => {
    const user = userEvent.setup();
    mocks.inspectSessionWorktree.mockResolvedValueOnce(dirty).mockRejectedValueOnce(new Error("inspection failed"));
    render(<WorktreeCleanupDialog target={{ mode: "delete", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={vi.fn()} />);
    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(2);
    expect(mocks.deleteSession).not.toHaveBeenCalled();

    mocks.inspectSessionWorktree.mockResolvedValueOnce(dirty);
    mocks.deleteSession.mockResolvedValueOnce({ result: { sessionId: "s1", worktree: { action: "removed", discarded: true }, deletedChildren: [] } });
    await user.click(screen.getByRole("button", { name: labels.deleteSessionDiscard }));
    expect(mocks.deleteSession).toHaveBeenCalledTimes(1);
    const reread = mocks.inspectSessionWorktree.mock.invocationCallOrder[2];
    expect(reread).toBeLessThan(mocks.deleteSession.mock.invocationCallOrder[0]);
    expect(mocks.inspectSessionWorktree).toHaveBeenLastCalledWith("s1");
  });

  // OPUS-R5-D01: the re-read saw an ignored .env the user was never shown, so the backend refused the
  // KeepBranch confirmation as stale. The dialog shows Core's current state and waits for a new
  // choice: nothing is sent again by itself, and the next Delete carries the newly shown state.
  it("after a stale refusal of a delete, shows the newly read files and requires a new confirmation", async () => {
    const user = userEvent.setup();
    const clean: WorktreeInspection = { ...dirty, dirtyFiles: [], unappliedCommits: ["c0ffee0000aa"], inspectionToken: "tok-1" };
    const withEnv: WorktreeInspection = { ...clean, statusDigest: "digest-2", ignoredFiles: [".env"], inspectionToken: "tok-3" };
    // Opening, the re-read before the delete, the read after the stale refusal, the next re-read.
    mocks.inspectSessionWorktree.mockResolvedValueOnce(clean).mockResolvedValueOnce(withEnv).mockResolvedValue(withEnv);
    mocks.deleteSession
      .mockResolvedValueOnce({ refusal: { code: "stale", message: "delete/remove target no longer matches" } })
      .mockResolvedValueOnce({ result: { sessionId: "s1", worktree: { action: "removed", branchKept: true }, deletedChildren: [] } });
    const onCompleted = vi.fn();
    render(<WorktreeCleanupDialog target={{ mode: "delete", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);

    expect(await screen.findByText("c0ffee0000")).toBeInTheDocument();
    expect(screen.queryByText(".env")).toBeNull();
    await user.click(screen.getByRole("button", { name: labels.deleteSessionKeepBranch }));
    expect(mocks.deleteSession).toHaveBeenLastCalledWith("s1", expect.objectContaining({ keepBranch: true, inspectionToken: "tok-1", expectedStatusDigest: "digest-1" }));
    expect(await screen.findByText(labels.worktreeRefusalChanged)).toBeInTheDocument();
    expect(await screen.findByText(".env")).toBeInTheDocument();
    expect(mocks.deleteSession).toHaveBeenCalledTimes(1);
    expect(onCompleted).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: labels.deleteSessionKeepBranch }));
    expect(mocks.deleteSession).toHaveBeenCalledTimes(2);
    expect(mocks.deleteSession).toHaveBeenLastCalledWith("s1", expect.objectContaining({ keepBranch: true, inspectionToken: "tok-3", expectedStatusDigest: "digest-2" }));
    expect(onCompleted).toHaveBeenCalledWith(["s1"]);
  });

  // OPUS-HBS08-I01: Core refuses a KeepBranch Remove whose checkout changed after Desktop's last check,
  // and the backend now answers that refusal as a typed stale refusal carrying Core's fresh inspection.
  it("after a late change refuses a KeepBranch remove, shows the fresh risks and binds only a new confirmation to the new token", async () => {
    const user = userEvent.setup();
    const clean: WorktreeInspection = { ...dirty, dirtyFiles: [], unappliedCommits: ["c0ffee0000aa"], removeInspectionToken: "rtok-1" };
    const withEnv: WorktreeInspection = { ...clean, statusDigest: "digest-2", ignoredFiles: [".env"], removeInspectionToken: "rtok-2" };
    mocks.inspectSessionWorktree.mockResolvedValue(clean);
    mocks.removeSessionWorktree
      .mockResolvedValueOnce({ refusal: { code: "stale", message: "session worktree changed since it was inspected", inspection: withEnv } })
      .mockResolvedValueOnce({ result: { action: "removed", branchKept: true } });
    const onCompleted = vi.fn();
    render(<WorktreeCleanupDialog target={{ mode: "remove", sessionId: "s1" }} labels={labels} onClose={vi.fn()} onCompleted={onCompleted} />);

    expect(await screen.findByText("c0ffee0000")).toBeInTheDocument();
    expect(screen.queryByText(".env")).toBeNull();
    await user.click(screen.getByRole("button", { name: labels.worktreeKeepBranch }));
    expect(mocks.removeSessionWorktree).toHaveBeenLastCalledWith("s1", expect.objectContaining({ keepBranch: true, inspectionToken: "rtok-1", expectedStatusDigest: "digest-1" }));
    expect(await screen.findByText(labels.worktreeRefusalChanged)).toBeInTheDocument();
    expect(await screen.findByText(".env")).toBeInTheDocument();
    // Nothing is sent again on its own: the refusal waits for the user.
    expect(mocks.removeSessionWorktree).toHaveBeenCalledTimes(1);
    expect(onCompleted).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: labels.worktreeKeepBranch }));
    expect(mocks.removeSessionWorktree).toHaveBeenCalledTimes(2);
    expect(mocks.removeSessionWorktree).toHaveBeenLastCalledWith("s1", expect.objectContaining({ keepBranch: true, inspectionToken: "rtok-2", expectedStatusDigest: "digest-2" }));
    expect(onCompleted).toHaveBeenCalledWith([]);
  });
});

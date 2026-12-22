import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { DeleteSessionOutcome, WorktreeInspection } from "../../types";
import { WorktreeCleanupDialog } from "./WorktreeCleanupDialog";

const mocks = vi.hoisted(() => ({
  inspectSessionWorktree: vi.fn(),
  removeSessionWorktree: vi.fn(),
  deleteSession: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const inspectionOf = (sessionId: string, digest: string, file: string): WorktreeInspection => ({
  sessionId,
  role: "owner",
  path: `/repo/.lumencortex-worktrees/${sessionId}`,
  branch: `lumencortex/${sessionId}`,
  exists: true,
  registered: true,
  branchExists: true,
  head: `head-${sessionId}`,
  statusDigest: digest,
  dirtyFiles: [file],
});

describe("SR-04: WorktreeCleanupDialog operation identity and post-close committed mutation cleanup", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
  });

  // SR-04 (a): switching mode ("remove" -> "delete") on the SAME sessionId must start a new operation
  // identity, clear prior refusal/inspection, re-inspect, and ignore late answers from the old mode.
  it("isolates state and re-inspects when switching from remove to delete on the same session", async () => {
    const removeInspect = Promise.withResolvers<WorktreeInspection>();
    const deleteInspect = Promise.withResolvers<WorktreeInspection>();
    mocks.inspectSessionWorktree
      .mockReturnValueOnce(removeInspect.promise)
      .mockReturnValueOnce(deleteInspect.promise);

    const view = render(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        target={{ mode: "remove", sessionId: "s1" }}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={vi.fn()}
      />,
    );
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(1);

    // Switch mode on the exact same sessionId without closing first.
    view.rerender(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        target={{ mode: "delete", sessionId: "s1" }}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={vi.fn()}
      />,
    );
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(2);

    // Late remove inspection resolves AFTER mode switched to delete -> must be ignored!
    await act(async () => { removeInspect.resolve(inspectionOf("s1", "digest-old-remove", "stale-remove.txt")); });
    expect(screen.queryByText("stale-remove.txt")).toBeNull();

    // Fresh delete inspection resolves -> fills delete dialog cleanly.
    await act(async () => { deleteInspect.resolve(inspectionOf("s1", "digest-fresh-delete", "fresh-delete.txt")); });
    expect(await screen.findByText("fresh-delete.txt")).toBeInTheDocument();
  });

  // SR-04 (b): closing the dialog while deleteSession is in flight must NOT drop a committed deletion's
  // parent-owner notification (tabs, session list, state refresh).
  it("still notifies parent owner when a committed deleteSession resolves after the dialog closed", async () => {
    const user = userEvent.setup();
    const deleteDeferred = Promise.withResolvers<DeleteSessionOutcome>();
    mocks.inspectSessionWorktree.mockResolvedValue(inspectionOf("s1", "digest-1", "draft.txt"));
    mocks.deleteSession.mockReturnValueOnce(deleteDeferred.promise);

    const onCompleted = vi.fn();
    const view = render(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        target={{ mode: "delete", sessionId: "s1" }}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={onCompleted}
      />,
    );

    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    expect(mocks.deleteSession).toHaveBeenCalledTimes(1);

    // User closes the dialog while deleteSession is still in flight.
    view.rerender(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        target={null}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={onCompleted}
      />,
    );

    // Core commits the deletion! Parent owner MUST still be notified so tabs/list/state clean up.
    await act(async () => {
      deleteDeferred.resolve({
        result: { sessionId: "s1", worktree: { action: "removed", discarded: true }, deletedChildren: ["child-1"] },
      });
    });

    expect(onCompleted).toHaveBeenCalledTimes(1);
    expect(onCompleted).toHaveBeenCalledWith(["s1", "child-1"]);
  });

  // SR-04 (c): if a deleteSession returns a REFUSAL after the dialog closed, do NOT notify completion
  // and do NOT kick off a stray re-inspection.
  it("ignores a late refusal after the dialog closed without calling onCompleted or re-inspecting", async () => {
    const user = userEvent.setup();
    const deleteDeferred = Promise.withResolvers<DeleteSessionOutcome>();
    mocks.inspectSessionWorktree.mockResolvedValue(inspectionOf("s1", "digest-1", "draft.txt"));
    mocks.deleteSession.mockReturnValueOnce(deleteDeferred.promise);

    const onCompleted = vi.fn();
    const view = render(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        target={{ mode: "delete", sessionId: "s1" }}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={onCompleted}
      />,
    );

    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    view.rerender(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        target={null}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={onCompleted}
      />,
    );

    await act(async () => {
      deleteDeferred.resolve({ refusal: { code: "refused", message: "PRECONDITION_FAILED" } });
    });

    expect(onCompleted).not.toHaveBeenCalled();
    // Opening and the re-read before the delete (OPUS-R5-D01); nothing after the late refusal.
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(2);
  });

  // SR-04 (d): switching workspace while deleteSession for workspace A is in flight must NOT fire
  // workspace A's completion into workspace B.
  it("suppresses post-close completion if the open workspace switched before deleteSession resolved", async () => {
    const user = userEvent.setup();
    const deleteDeferred = Promise.withResolvers<DeleteSessionOutcome>();
    mocks.inspectSessionWorktree.mockResolvedValue(inspectionOf("s1", "digest-1", "draft.txt"));
    mocks.deleteSession.mockReturnValueOnce(deleteDeferred.promise);

    const onCompleted = vi.fn();
    const view = render(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        target={{ mode: "delete", sessionId: "s1" }}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={onCompleted}
      />,
    );

    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));

    // Workspace switched from /ws-a to /ws-b while deleteSession was in flight.
    view.rerender(
      <WorktreeCleanupDialog
        workspace="/ws-b"
        target={null}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={onCompleted}
      />,
    );

    await act(async () => {
      deleteDeferred.resolve({
        result: { sessionId: "s1", worktree: { action: "removed", discarded: true }, deletedChildren: [] },
      });
    });

    expect(onCompleted).not.toHaveBeenCalled();
  });
});

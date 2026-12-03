import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { WorktreeInspection } from "../../types";
import { WorkspaceOverlays } from "../../app/WorkspaceOverlays";
import { WorktreeCleanupDialog, type WorktreeCleanupTarget } from "./WorktreeCleanupDialog";

const mocks = vi.hoisted(() => ({
  inspectSessionWorktree: vi.fn(),
  removeSessionWorktree: vi.fn(),
  deleteSession: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const labels = copy.en;

const inspectedA: WorktreeInspection & {
  workspace?: string;
  workspaceGeneration?: number;
  inspectionToken?: string;
} = {
  sessionId: "shared-s1",
  role: "owner",
  path: "/ws-a/.lumencortex-worktrees/shared-s1",
  branch: "lumencortex/shared-s1",
  exists: true,
  registered: true,
  branchExists: true,
  head: "head-a",
  statusDigest: "digest-a",
  dirtyFiles: ["a.txt"],
  workspace: "/ws-a",
  workspaceGeneration: 1,
  inspectionToken: "wtinsp-1-1",
  removeInspectionToken: "wtinsp-1-2",
};

describe("R4 Workpack F (R3-SOL-07) — End-to-end Delete/Remove owner binding", () => {
  beforeEach(() => {
    for (const fn of Object.values(mocks)) fn.mockReset();
  });

  it("sends full immutable owner binding (workspace, workspaceGeneration, checkoutPath, operation, inspectionToken) on Delete and Remove", async () => {
    const user = userEvent.setup();
    mocks.inspectSessionWorktree.mockResolvedValue(inspectedA);
    mocks.deleteSession.mockResolvedValue({
      result: { sessionId: "shared-s1", worktree: { action: "removed", discarded: true }, deletedChildren: [] },
    });
    mocks.removeSessionWorktree.mockResolvedValue({
      result: { action: "removed", discarded: true },
    });

    const targetDelete: WorktreeCleanupTarget = {
      mode: "delete",
      sessionId: "shared-s1",
      workspace: "/ws-a",
      workspaceGen: 1,
      checkoutPath: "/ws-a/.lumencortex-worktrees/shared-s1",
    };
    const view = render(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        workspaceGeneration={1}
        target={targetDelete}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={vi.fn()}
      />,
    );

    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    expect(mocks.deleteSession).toHaveBeenCalledTimes(1);
    expect(mocks.deleteSession).toHaveBeenLastCalledWith("shared-s1", {
      discard: { expectHead: "head-a", expectStatusDigest: "digest-a" },
      expectedWorkspace: "/ws-a",
      expectedWorkspaceGeneration: 1,
      expectedCheckoutPath: "/ws-a/.lumencortex-worktrees/shared-s1",
      expectedOperation: "delete",
      inspectionToken: "wtinsp-1-1",
      expectedHead: "head-a",
      expectedStatusDigest: "digest-a",
    });

    view.rerender(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        workspaceGeneration={1}
        target={{ ...targetDelete, mode: "remove" }}
        labels={labels}
        onClose={vi.fn()}
        onCompleted={vi.fn()}
      />,
    );
    await user.click(await screen.findByRole("button", { name: labels.worktreeDiscard }));
    expect(mocks.removeSessionWorktree).toHaveBeenCalledTimes(1);
    expect(mocks.removeSessionWorktree).toHaveBeenLastCalledWith("shared-s1", {
      discard: { expectHead: "head-a", expectStatusDigest: "digest-a" },
      expectedWorkspace: "/ws-a",
      expectedWorkspaceGeneration: 1,
      expectedCheckoutPath: "/ws-a/.lumencortex-worktrees/shared-s1",
      expectedOperation: "remove",
      inspectionToken: "wtinsp-1-2",
      expectedHead: "head-a",
      expectedStatusDigest: "digest-a",
    });
  });

  it("refuses to submit Delete/Remove if inspection owner or checkoutPath drifted from the opened target", async () => {
    const user = userEvent.setup();
    mocks.inspectSessionWorktree.mockResolvedValue({
      ...inspectedA,
      path: "/ws-a/.lumencortex-worktrees/different-checkout",
    });
    const onClose = vi.fn();

    render(
      <WorktreeCleanupDialog
        workspace="/ws-a"
        workspaceGeneration={1}
        target={{
          mode: "delete",
          sessionId: "shared-s1",
          workspace: "/ws-a",
          workspaceGen: 1,
          checkoutPath: "/ws-a/.lumencortex-worktrees/shared-s1",
        }}
        labels={labels}
        onClose={onClose}
        onCompleted={vi.fn()}
      />,
    );

    // Flush inspection promise: drifted checkout path must NOT offer a confirm button bound to the wrong checkout!
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button", { name: labels.deleteSessionDiscard })).toBeNull();
    expect(onClose).toHaveBeenCalled();
    expect(mocks.deleteSession).not.toHaveBeenCalled();
    expect(user).toBeDefined();
  });

  it("WorkspaceOverlays forwards workspaceGeneration so A(gen 1) -> B(gen 2) -> A(gen 3) invalidates stale target with zero Host calls", async () => {
    mocks.inspectSessionWorktree.mockResolvedValue(inspectedA);
    const onClose = vi.fn();
    const target: WorktreeCleanupTarget = {
      mode: "delete",
      sessionId: "shared-s1",
      workspace: "/ws-a",
      workspaceGen: 1,
    };

    const view = render(
      <WorkspaceOverlays
        workspace="/ws-a"
        workspaceGeneration={1}
        worktreeCleanupTarget={target}
        error=""
        notice={null}
        labels={labels}
        onWorktreeCleanupClose={onClose}
        onWorktreeCleanupCompleted={vi.fn()}
        onClearError={vi.fn()}
        onDismissNotice={vi.fn()}
      />,
    );

    expect(await screen.findByRole("button", { name: labels.deleteSessionDiscard })).toBeInTheDocument();

    // Workspace switched A (gen 1) -> B (gen 2) -> A (gen 3): same path "/ws-a", same sessionId "shared-s1", NEW generation!
    view.rerender(
      <WorkspaceOverlays
        workspace="/ws-a"
        workspaceGeneration={3}
        worktreeCleanupTarget={target}
        error=""
        notice={null}
        labels={labels}
        onWorktreeCleanupClose={onClose}
        onWorktreeCleanupCompleted={vi.fn()}
        onClearError={vi.fn()}
        onDismissNotice={vi.fn()}
      />,
    );

    expect(screen.queryByRole("button", { name: labels.deleteSessionDiscard })).toBeNull();
    expect(onClose).toHaveBeenCalled();
    expect(mocks.deleteSession).not.toHaveBeenCalled();
  });

  it("records a committed delete after A→B→A without closing or refreshing the new owner", async () => {
    const user = userEvent.setup();
    const deleted = Promise.withResolvers<{result: {sessionId: string; worktree: {action: string}}}>();
    mocks.inspectSessionWorktree.mockResolvedValue(inspectedA);
    mocks.deleteSession.mockReturnValue(deleted.promise);
    const onClose = vi.fn(), onCompleted = vi.fn(), onCrossWorkspaceDeleted = vi.fn();
    const target: WorktreeCleanupTarget = { mode: "delete", sessionId: "shared-s1", workspace: "/ws-a", workspaceGen: 1 };
    const dialog = (workspace: string, generation: number, picked: WorktreeCleanupTarget | null) => (
      <WorktreeCleanupDialog workspace={workspace} workspaceGeneration={generation} target={picked}
        labels={labels} onClose={onClose} onCompleted={onCompleted} onCrossWorkspaceDeleted={onCrossWorkspaceDeleted} />
    );
    const view = render(dialog("/ws-a", 1, target));
    await user.click(await screen.findByRole("button", { name: labels.deleteSessionDiscard }));
    view.rerender(dialog("/ws-b", 2, null));
    view.rerender(dialog("/ws-a", 3, null));
    await act(async () => { deleted.resolve({ result: {sessionId: target.sessionId, worktree: {action: "removed"}} }); });
    expect(onClose).not.toHaveBeenCalled();
    expect(onCompleted).not.toHaveBeenCalled();
    expect(onCrossWorkspaceDeleted).toHaveBeenCalledWith([target.sessionId], "/ws-a");
  });
});

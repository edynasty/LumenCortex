import { act, fireEvent, render, renderHook, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createElement, useState } from "react";
import { WorktreeCleanupDialog, type WorktreeCleanupTarget } from "./WorktreeCleanupDialog";
import { useAllSessions } from "../sessions/useAllSessions";
import { useSessionMaintenanceActions } from "../../app/hooks/useSessionMaintenanceActions";
import { copy } from "../../lib/i18n/app-copy";
import type { Session, WorkspaceState } from "../../types";

const mocks = vi.hoisted(() => ({
  inspectSessionWorktree: vi.fn(),
  deleteSession: vi.fn(),
  removeSessionWorktree: vi.fn(),
  listSessions: vi.fn(),
  state: vi.fn(),
  runShell: vi.fn(),
  updateSessionUI: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

const makeSession = (id: string, updatedAt = "2026-12-03T00:00:00Z"): Session => ({
  id,
  goal: id,
  status: "completed",
  createdAt: updatedAt,
  updatedAt,
});

beforeEach(() => {
  vi.resetAllMocks();
});

describe("R3 Workpack C — Cross-workspace Delete, A->B->A, and Tombstone Projection", () => {
  // R2-SOL-04 + C1: switching active workspace A -> B invalidates A's dialog even when target prop
  // remains AND even when Workspace B contains a session with the exact same sessionId ("s1").
  it("invalidates A's delete confirmation when active workspace changes to B with identical sessionId", async () => {
    mocks.inspectSessionWorktree.mockResolvedValue({
      sessionId: "s1",
      path: "/project-a",
      exists: true,
      registered: false,
      branchExists: false,
    });
    mocks.deleteSession.mockResolvedValue({ result: { sessionId: "s1", deletedChildren: [] } });

    const onClose = vi.fn();
    const onCompleted = vi.fn();
    const target: WorktreeCleanupTarget = { mode: "delete", sessionId: "s1", workspace: "/project-a" };

    const view = render(
      createElement(WorktreeCleanupDialog, {
        workspace: "/project-a",
        target,
        labels: copy.en,
        onClose,
        onCompleted,
      }),
    );

    await screen.findByRole("button", { name: copy.en.deleteSessionSafe });

    // Switch active workspace to B (which also has a session named "s1"), keeping old target prop.
    view.rerender(
      createElement(WorktreeCleanupDialog, {
        workspace: "/project-b",
        target,
        labels: copy.en,
        onClose,
        onCompleted,
      }),
    );

    const staleBtn = screen.queryByRole("button", { name: copy.en.deleteSessionSafe });
    if (staleBtn) fireEvent.click(staleBtn);

    expect(mocks.deleteSession).not.toHaveBeenCalled();
    expect(onClose).toHaveBeenCalled();
  });

  // C2 (A -> B -> A): a slow bridge.state() refresh started during A (gen 1) resolving AFTER
  // switching A -> B -> A (gen 3) must NOT overwrite A's fresh state.
  it("drops stale A (gen 1) state refresh returning after A -> B -> A (gen 3)", async () => {
    const staleState = Promise.withResolvers<WorkspaceState>();
    mocks.state.mockReturnValueOnce(staleState.promise);

    const initialA1: WorkspaceState = {
      workspace: "/project-a",
      sessions: [makeSession("s-old")],
      activeRuns: [],
    };
    const freshA3: WorkspaceState = {
      workspace: "/project-a",
      sessions: [makeSession("s-fresh-after-return")],
      activeRuns: [],
    };

    const { result, rerender } = renderHook(
      ({ ws, wsState }: { ws: string; wsState: WorkspaceState }) => {
        const [workspaceState, setWorkspaceState] = useState<WorkspaceState>(wsState);
        const actions = useSessionMaintenanceActions({
          workspace: ws,
          selectedSessionId: "",
          busy: false,
          command: "",
          setWorkspaceState,
          closeSessionTabs: vi.fn(),
          setBusy: vi.fn(),
          setError: vi.fn(),
          setWorktreeCleanupTarget: vi.fn(),
          refreshCurrent: vi.fn().mockResolvedValue(undefined),
          resetSessionRuntime: vi.fn(),
        });
        return { workspaceState, setWorkspaceState, actions };
      },
      { initialProps: { ws: "/project-a", wsState: initialA1 } },
    );

    // Start cleanup refresh in A (gen 1).
    let pending!: Promise<void>;
    act(() => {
      pending = result.current.actions.completeWorktreeCleanup(["s-deleted"]);
    });

    // Switch A -> B -> A with fresh A state.
    rerender({ ws: "/project-b", wsState: { workspace: "/project-b", sessions: [], activeRuns: [] } });
    act(() => {
      result.current.setWorkspaceState({ workspace: "/project-b", sessions: [], activeRuns: [] });
    });
    rerender({ ws: "/project-a", wsState: freshA3 });
    act(() => {
      result.current.setWorkspaceState(freshA3);
    });

    // Now the stale A(gen 1) bridge.state() resolves with old rows.
    await act(async () => {
      staleState.resolve({
        workspace: "/project-a",
        sessions: [makeSession("s-stale-from-gen1")],
        activeRuns: [],
      });
      await pending;
    });

    expect(result.current.workspaceState.sessions.map((s) => s.id)).toEqual(["s-fresh-after-return"]);
  });

  // R2-SOL-05 + C3: forget() must immediately hide deleted rows from BOTH fetched AND stale live rows,
  // even when bridge.state() has not returned or failed; and late delete receipts for A arriving while
  // viewing B must protect A after A -> B -> A without mutating B.
  it("hides deleted session from stale live rows and preserves A tombstones across A -> B -> A", async () => {
    const deletedA = makeSession("s-shared");
    const liveB = makeSession("s-shared"); // Same ID in Workspace B!
    mocks.listSessions
      .mockResolvedValueOnce({ sessions: [deletedA] }) // A initial
      .mockResolvedValueOnce({ sessions: [liveB] }) // B initial
      .mockResolvedValueOnce({ sessions: [deletedA] }); // A stale reload before Core reflects delete

    const { result, rerender } = renderHook(
      ({ ws, live }: { ws: string; live: Session[] }) =>
        useAllSessions({ enabled: true, workspace: ws, live }),
      { initialProps: { ws: "/project-a", live: [deletedA] } },
    );

    await waitFor(() => expect(result.current.status).toBe("ready"));
    expect(result.current.sessions.map((s) => s.id)).toEqual(["s-shared"]);

    // R2-SOL-05: forget while stale live STILL contains s-shared -> immediately hidden!
    act(() => result.current.forget(["s-shared"]));
    expect(result.current.sessions.map((s) => s.id)).toEqual([]);

    // Switch to B: B's session with the SAME ID "s-shared" must NOT be hidden by A's tombstone!
    rerender({ ws: "/project-b", live: [liveB] });
    await waitFor(() => expect(result.current.sessions.map((s) => s.id)).toEqual(["s-shared"]));

    // Return to A with stale live still carrying deletedA -> A's tombstone must STILL keep it hidden!
    rerender({ ws: "/project-a", live: [deletedA] });
    expect(result.current.sessions.map((s) => s.id)).toEqual([]);
  });

  // C3: late delete receipt from A arriving after switching to B updates A's tombstones without
  // mutating B's live state, tabs, or open dialog; and a failed bridge.state() after delete on A
  // keeps the deleted session removed from live state.
  it("handles late delete receipt for A while on B without mutating B, and keeps deleted row hidden if state refresh fails", async () => {
    mocks.state.mockRejectedValueOnce(new Error("state read temporarily unavailable"));
    const closeSessionTabs = vi.fn();
    const setTarget = vi.fn();
    const setError = vi.fn();

    const { result, rerender } = renderHook(
      ({ ws }: { ws: string }) => {
        const [workspaceState, setWorkspaceState] = useState<WorkspaceState>({
          workspace: "/project-a",
          sessions: [makeSession("s-del"), makeSession("s-keep")],
          activeRuns: [],
        });
        const actions = useSessionMaintenanceActions({
          workspace: ws,
          selectedSessionId: "",
          busy: false,
          command: "",
          setWorkspaceState,
          closeSessionTabs,
          setBusy: vi.fn(),
          setError,
          setWorktreeCleanupTarget: setTarget,
          refreshCurrent: vi.fn().mockResolvedValue(undefined),
          resetSessionRuntime: vi.fn(),
        });
        return { workspaceState, setWorkspaceState, actions };
      },
      { initialProps: { ws: "/project-a" } },
    );

    // Delete on A while bridge.state() fails -> s-del is STILL immediately pruned from live state!
    await act(async () => {
      await result.current.actions.completeWorktreeCleanup(["s-del"], "/project-a");
    });
    expect(result.current.workspaceState.sessions.map((s) => s.id)).toEqual(["s-keep"]);

    // Now switch to B and deliver a late delete receipt for "/project-a" -> B must be untouched!
    closeSessionTabs.mockClear();
    setTarget.mockClear();
    setError.mockClear();
    const stateB: WorkspaceState = { workspace: "/project-b", sessions: [makeSession("s-same-id")], activeRuns: [] };
    rerender({ ws: "/project-b" });
    act(() => result.current.setWorkspaceState(stateB));

    await act(async () => {
      await result.current.actions.completeWorktreeCleanup(["s-same-id"], "/project-a");
    });
    expect(result.current.workspaceState.sessions.map((s) => s.id)).toEqual(["s-same-id"]);
    expect(closeSessionTabs).not.toHaveBeenCalled();
    expect(setTarget).not.toHaveBeenCalled();
    expect(setError).not.toHaveBeenCalled();
  });
});

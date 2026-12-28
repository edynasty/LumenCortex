import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import { useAgentActions } from "./useAgentActions";
import type { Session } from "../../types";

const mocks = vi.hoisted(() => ({
  createSessionWithRuntime: vi.fn(),
  updateSessionUI: vi.fn(),
  startAgent: vi.fn(),
  continueAgent: vi.fn(),
  cancelSubtree: vi.fn(),
  approveWorkflowGate: vi.fn(),
  state: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

describe("SR-06: frontend handling of persisted session when worktree provisioning fails", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.state.mockResolvedValue({ workspace: "/repo", sessions: [], activeRuns: [] });
  });

  it("navigates to the persisted thread, surfaces worktree provision error, and does NOT auto-start a local run", async () => {
    const partialSession: Session = {
      id: "session-wt-failed",
      createdAt: "2026-12-02T00:00:00Z",
      updatedAt: "2026-12-02T00:00:00Z",
      status: "idle",
      goal: "isolated worktree task",
      runtime: { kind: "local" },
      worktreeError: "worktree creation failed: permission denied",
    };
    mocks.createSessionWithRuntime.mockResolvedValueOnce(partialSession);

    const onCreated = vi.fn();
    const setError = vi.fn();
    const setGoal = vi.fn();
    const setWorkspaceState = vi.fn();
    const setRuntimeKind = vi.fn();

    const { result } = renderHook(() => useAgentActions({
      selectedSessionId: "",
      currentSession: undefined,
      running: false,
      busy: false,
      workspace: "/repo",
      goal: "isolated worktree task",
      contextPaths: [],
      contextLabel: "Context",
      quotes: [],
      quoteTarget: { workspace: "/repo", checkoutKey: "", label: "Project", id: "" },
      quoteCopy: { header: "", source: "", sourceDiff: "", truncated: "", otherCheckout: "", blocked: "" },
      clearQuotes: vi.fn(),
      runtimeKind: "worktree",
      getAgentConfig: () => ({ policy: "workspace", maxSteps: 8 }),
      setWorkspaceState,
      onCreated,
      onReviewSent: vi.fn(),
      setGoal,
      clearContextPaths: vi.fn(),
      setRuntimeKind,
      setBusy: vi.fn(),
      setError,
      stopCopy: copy.en,
      onNotice: vi.fn(),
      refreshCurrent: vi.fn().mockResolvedValue(undefined),
      resetSessionRuntime: vi.fn(),
      workflowSummary: null,
      replaceWorkflowSummary: vi.fn(),
    }));

    await act(async () => {
      await result.current.submitTask({ preventDefault: vi.fn() } as unknown as React.FormEvent<HTMLFormElement>);
    });

    // Must bind/navigate to the persisted thread so user does NOT create duplicates on retry.
    expect(onCreated).toHaveBeenCalledWith("session-wt-failed");
    expect(setWorkspaceState).toHaveBeenCalled();
    expect(setGoal.mock.calls[0][0]("isolated worktree task")).toBe("");
    expect(setRuntimeKind).toHaveBeenCalledWith("local");
    // Must NOT silently start the agent in local mode when worktree provisioning failed!
    expect(mocks.startAgent).not.toHaveBeenCalled();
    // Must explicitly show the worktree provisioning failure to the user.
    expect(setError).toHaveBeenLastCalledWith(expect.stringContaining("worktree creation failed: permission denied"));
  });
});

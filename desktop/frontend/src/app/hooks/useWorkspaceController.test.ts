import { act, renderHook, waitFor } from "@testing-library/react";
import { createElement, type ReactNode } from "react";
import { UpdateRecoveryContext } from "../../lib/desktop-update";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useWorkspaceController } from "./useWorkspaceController";
import type { ConfigState } from "../../types";

const mocks = vi.hoisted(() => ({
  state: vi.fn(),
  configState: vi.fn(),
  trustWorkspace: vi.fn(),
  pickWorkspace: vi.fn(),
  openWorkspace: vi.fn(),
  missingDirectories: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
}));

function configFor(workspace: string, model: string, overrides: Partial<ConfigState> = {}): ConfigState {
  return {
    workspace,
    trusted: false,
    model,
    failover: [],
    models: [],
    warnings: [],
    globalPath: "/home/.config/lumencortex/lumencortex.json",
    globalDigest: "sha256:one",
    concurrency: {
      current: { maxAgents: 16, maxChildrenPerParent: 8 },
      default: { maxAgents: 16, maxChildrenPerParent: 8 },
      max: { maxAgents: 64, maxChildrenPerParent: 32 },
    },
    ...overrides,
  };
}

const emptyState = { workspace: "", sessions: [], activeRuns: [] };

describe("useWorkspaceController", () => {
  beforeEach(() => {
    localStorage.clear();
    for (const mock of Object.values(mocks)) mock.mockReset();
    mocks.missingDirectories.mockResolvedValue([]);
  });

  it("marks recent projects whose directory is gone and removes one from the list only", async () => {
    localStorage.setItem("lcx-recent-projects", JSON.stringify(["/repo-a", "/gone", "/repo-c"]));
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo-a" });
    mocks.configState.mockImplementation(async () => configFor("/repo-a", "alpha/main"));
    mocks.missingDirectories.mockImplementation(async (paths: string[]) => paths.filter((p) => p === "/gone"));

    const { result } = renderHook(() => useWorkspaceController({ setError: vi.fn() }));
    await waitFor(() => expect(result.current.missingProjects).toEqual(["/gone"]));

    act(() => result.current.removeRecentProject("/gone"));
    expect(result.current.recentProjects).toEqual(["/repo-a", "/repo-c"]);
    expect(JSON.parse(localStorage.getItem("lcx-recent-projects") || "[]")).toEqual(["/repo-a", "/repo-c"]);
    await waitFor(() => expect(result.current.missingProjects).toEqual([]));
    expect(mocks.openWorkspace).not.toHaveBeenCalled();
  });

  it("tracks recent projects and reloads Core's configuration when the workspace changes", async () => {
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo-a" });
    mocks.configState.mockImplementation(async () => configFor("/repo-a", "alpha/main"));
    mocks.openWorkspace.mockResolvedValue({ ...emptyState, workspace: "/repo-b" });

    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));

    await waitFor(() => expect(result.current.config.model).toBe("alpha/main"));
    await waitFor(() => expect(result.current.recentProjects[0]).toBe("/repo-a"));

    mocks.configState.mockImplementation(async () => configFor("/repo-b", "beta/code"));
    let opened: string | null = null;
    await act(async () => {
      opened = await result.current.openWorkspace("/repo-b");
    });

    expect(opened).toBe("/repo-b");
    await waitFor(() => expect(result.current.config.model).toBe("beta/code"));
    expect(result.current.recentProjects[0]).toBe("/repo-b");
    expect(result.current.recentProjects).toContain("/repo-a");
    expect(result.current.opening).toBe(false);
  });

  it("is busy while a project opens and reports the open error", async () => {
    mocks.state.mockResolvedValue(emptyState);
    mocks.configState.mockResolvedValue(configFor("", ""));
    const pending = Promise.withResolvers<never>();
    mocks.openWorkspace.mockReturnValue(pending.promise);

    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));

    let opened: Promise<string | null> = Promise.resolve(null);
    act(() => {
      opened = result.current.openWorkspace("/locked");
    });
    expect(result.current.opening).toBe(true);

    await act(async () => {
      pending.reject(new Error("database is open in another process; close it to change the schema"));
      expect(await opened).toBeNull();
    });

    expect(result.current.opening).toBe(false);
    expect(setError).toHaveBeenLastCalledWith("Error: database is open in another process; close it to change the schema");
  });

  it("does not transfer a trust click to a different opening even at the same path", async () => {
    const owner = { ...emptyState, workspace: "/repo", workspaceGeneration: 1 };
    mocks.state.mockResolvedValue(owner);
    mocks.configState.mockResolvedValue(configFor("/repo", "a/b"));
    const opening = Promise.withResolvers<typeof owner>();
    mocks.openWorkspace.mockReturnValue(opening.promise);
    const { result } = renderHook(() => useWorkspaceController({ setError: vi.fn() }));
    await waitFor(() => expect(result.current.config.workspace).toBe("/repo"));
    const oldTrust = result.current.trustWorkspace;
    act(() => { void result.current.openWorkspace("/repo"); });
    expect(await result.current.trustWorkspace()).toBe("WORKSPACE_CHANGED");
    await act(async () => opening.resolve({ ...owner, workspaceGeneration: 2 }));
    expect(await oldTrust()).toBe("WORKSPACE_CHANGED");
    expect(mocks.trustWorkspace).not.toHaveBeenCalled();
  });

  it("trusts the workspace with the digest it last read", async () => {
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo", workspaceGeneration: 7 });
    mocks.configState.mockResolvedValue(configFor("/repo", "a/b"));
    mocks.trustWorkspace.mockResolvedValue(configFor("/repo", "a/b", { trusted: true, globalDigest: "sha256:two" }));

    const setError = vi.fn(); // stable, like the state setter App passes
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.state.workspace).toBe("/repo"));
    await waitFor(() => expect(result.current.config.globalDigest).toBe("sha256:one"));
    await act(async () => undefined);

    await act(async () => {
      expect(await result.current.trustWorkspace()).toBe("");
    });

    expect(mocks.trustWorkspace).toHaveBeenCalledWith("sha256:one", 7);
    expect(result.current.config.trusted).toBe(true);
    expect(result.current.config.globalDigest).toBe("sha256:two");
  });

  it("refreshes the configuration and answers the conflict when the global file changed", async () => {
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo" });
    mocks.configState.mockResolvedValue(configFor("/repo", "a/b"));
    mocks.trustWorkspace.mockRejectedValue(new Error("PRECONDITION_FAILED: global configuration changed concurrently"));

    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.config.globalDigest).toBe("sha256:one"));

    mocks.configState.mockResolvedValue(configFor("/repo", "a/b", { globalDigest: "sha256:newer" }));
    await act(async () => {
      expect(await result.current.trustWorkspace()).toContain("PRECONDITION_FAILED");
    });

    expect(result.current.config.globalDigest).toBe("sha256:newer");
    expect(result.current.config.trusted).toBe(false);
    expect(setError).not.toHaveBeenCalledWith(expect.stringContaining("PRECONDITION_FAILED"));
    expect(result.current.trusting).toBe(false);
  });

  // The file can change in an editor or the CLI while the app is in the background; the picker
  // must not keep showing a default Core no longer uses for a new task.
  it("reopens the project the user last worked in when the app starts without one", async () => {
    localStorage.setItem("lcx-recent-projects", JSON.stringify(["/last", "/older"]));
    mocks.state.mockResolvedValue(emptyState);
    mocks.configState.mockResolvedValue(configFor("", "alpha/main"));
    mocks.openWorkspace.mockResolvedValue({ ...emptyState, workspace: "/last" });
    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.state.workspace).toBe("/last"));
    expect(mocks.openWorkspace).toHaveBeenCalledWith("/last");
    expect(result.current.opening).toBe(false);
  });

  it("stays on the welcome screen without an error when the last project cannot be opened", async () => {
    localStorage.setItem("lcx-recent-projects", JSON.stringify(["/gone"]));
    mocks.state.mockResolvedValue(emptyState);
    mocks.configState.mockResolvedValue(configFor("", "alpha/main"));
    mocks.openWorkspace.mockRejectedValue(new Error("no such directory"));
    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(mocks.openWorkspace).toHaveBeenCalledWith("/gone"));
    await waitFor(() => expect(result.current.opening).toBe(false));
    expect(result.current.state.workspace).toBe("");
    expect(setError).not.toHaveBeenCalled();
  });

  it("does not reopen anything when the backend already has a project", async () => {
    localStorage.setItem("lcx-recent-projects", JSON.stringify(["/last"]));
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/open" });
    mocks.configState.mockResolvedValue(configFor("/open", "alpha/main"));
    const { result } = renderHook(() => useWorkspaceController({ setError: vi.fn() }));
    await waitFor(() => expect(result.current.state.workspace).toBe("/open"));
    expect(mocks.openWorkspace).not.toHaveBeenCalled();
  });

  it("clears stale values on ConfigGet failure and clears the notice on a successful retry", async () => {
    mocks.state.mockResolvedValue(emptyState);
    mocks.configState.mockResolvedValue(configFor("", "alpha/main", { trusted: true }));
    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.config.model).toBe("alpha/main"));
    mocks.configState.mockRejectedValueOnce(new Error("ambiguous configuration: found both a.yaml and a.json"));
    await act(() => result.current.refreshConfig());
    expect(result.current.configError).toContain("a.yaml and a.json");
    expect(result.current.config.trusted).toBe(false);
    expect(result.current.config.model).toBe("");
    await act(() => result.current.refreshConfig());
    expect(result.current.configError).toBe("");
    expect(result.current.config.model).toBe("alpha/main");
  });

  it("adopts the backend's reattached generation after a daemon restart without reopening it", async () => {
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo", workspaceGeneration: 2 });
    mocks.configState.mockResolvedValue(configFor("/repo", "alpha/main"));
    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.state.workspaceGeneration).toBe(2));
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo", workspaceGeneration: 3 });
    await act(() => result.current.refreshAfterRestart());
    expect(result.current.state.workspaceGeneration).toBe(3);
  });

  it.each(["/repo", ""])("adopts the recovered workspace %j when installation fails after a clean stop", async (workspace) => {
    let recovery = 0;
    const wrapper = ({ children }: { children: ReactNode }) => createElement(UpdateRecoveryContext.Provider, { value: recovery }, children);
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo", workspaceGeneration: 1 });
    mocks.configState.mockResolvedValue(configFor("/repo", "alpha/main"));
    const { result, rerender } = renderHook(() => useWorkspaceController({ setError: vi.fn() }), { wrapper });
    await waitFor(() => expect(result.current.state.workspaceGeneration).toBe(1));
    mocks.state.mockResolvedValue({ ...emptyState, workspace, workspaceGeneration: 3 });
    recovery = 8;
    rerender();
    await waitFor(() => expect(result.current.state).toMatchObject({ workspace, workspaceGeneration: 3 }));
    expect(mocks.openWorkspace).not.toHaveBeenCalled();
  });

  it.each(["open", "pick"])("keeps the reattached generation when %s fails on a future schema", async (kind) => {
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/previous", workspaceGeneration: 2 });
    mocks.configState.mockResolvedValue(configFor("/previous", "alpha/main"));
    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.state.workspaceGeneration).toBe(2));
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/previous", workspaceGeneration: 4 });
    const request = kind === "open" ? mocks.openWorkspace : mocks.pickWorkspace;
    request.mockRejectedValueOnce(new Error("SCHEMA_TOO_NEW: /future"));
    await act(async () => {
      expect(await (kind === "open" ? result.current.openWorkspace("/future") : result.current.pickWorkspace())).toBeNull();
    });
    expect(request).toHaveBeenCalledTimes(1);
    expect(result.current.state).toMatchObject({ workspace: "/previous", workspaceGeneration: 4 });
    expect(setError).toHaveBeenLastCalledWith("Error: SCHEMA_TOO_NEW: /future");
  });

  it("reloads Core's configuration when the window regains focus", async () => {
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo" });
    mocks.configState.mockResolvedValue(configFor("/repo", "alpha/main"));
    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.config.model).toBe("alpha/main"));

    mocks.configState.mockResolvedValue(configFor("/repo", "beta/code"));
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    await waitFor(() => expect(result.current.config.model).toBe("beta/code"));
  });

  it("never lets an older configuration response replace a newer one", async () => {
    // Core answers with whatever is current; only the focus read below is held back. Mount reads
    // twice (before and after the workspace is known), so a one-shot mock would run dry. setError
    // must be stable, as React's setter is in the app; a new function per render would re-read on
    // every render and hide a stale response.
    let current = configFor("/repo-a", "alpha/main");
    mocks.state.mockResolvedValue({ ...emptyState, workspace: "/repo-a" });
    mocks.configState.mockImplementation(async () => current);
    const setError = vi.fn();
    const { result } = renderHook(() => useWorkspaceController({ setError }));
    await waitFor(() => expect(result.current.recentProjects[0]).toBe("/repo-a"));
    await waitFor(() => expect(result.current.config.model).toBe("alpha/main"));

    // A focus refresh still reads project A when project B opens and is read.
    const slow = Promise.withResolvers<ConfigState>();
    mocks.configState.mockImplementationOnce(() => slow.promise);
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    current = configFor("/repo-b", "beta/code");
    const next = Promise.withResolvers<ConfigState>();
    mocks.configState.mockImplementationOnce(() => next.promise);
    mocks.openWorkspace.mockResolvedValue({ ...emptyState, workspace: "/repo-b" });
    await act(async () => {
      await result.current.openWorkspace("/repo-b");
    });
    expect(result.current.config.model).toBe("");
    expect(result.current.config.globalDigest).toBe("");
    await act(async () => next.resolve(current));
    await waitFor(() => expect(result.current.config.model).toBe("beta/code"));

    await act(async () => {
      slow.resolve(configFor("/repo-a", "alpha/main"));
      await slow.promise;
    });
    expect(result.current.config.workspace).toBe("/repo-b");
    expect(result.current.config.model).toBe("beta/code");
  });
});

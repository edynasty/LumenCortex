import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// The IDE's calls go to Core through the bridge; the controller is read for the checkout it works on
// and the shell it starts, which are the two things a project switch can aim at the wrong project.
const mocks = vi.hoisted(() => ({
  inspectSessionWorktree: vi.fn(),
  gitStatus: vi.fn(),
  sessionGitStatus: vi.fn(),
  terminalStart: vi.fn(),
  sessionTerminalStart: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({
  bridge: {
    inspectSessionWorktree: mocks.inspectSessionWorktree,
    gitStatus: mocks.gitStatus,
    sessionGitStatus: mocks.sessionGitStatus,
    terminalStart: mocks.terminalStart,
    sessionTerminalStart: mocks.sessionTerminalStart,
  },
  onTerminalOutput: () => () => undefined,
  onTerminalExit: () => () => undefined,
}));

import { workbench } from "../../workbench/store/store";
import type { WorkbenchState } from "../../workbench/store/types";
import { useIdeController } from "./useIdeController";

const WORKTREE = { key: "/wt/a", session: "s-a", branch: "lc/a" };

/** A project's state with the IDE tethered to a worktree of it. */
function stateOnWorktree(): WorkbenchState {
  const base = workbench.getState();
  return { ...base, ide: { ...base.ide, tether: { followed: "", pinned: "" }, checkout: { ...WORKTREE } } };
}

function setup(workspace: string, workbenchState: WorkbenchState) {
  return renderHook(({ ws, state }: { ws: string; state: WorkbenchState }) => useIdeController({ workspace: ws, checkoutUnavailable: "Checkout unavailable", workbenchState: state, onError: () => undefined }), {
    initialProps: { ws: workspace, state: workbenchState },
  });
}

beforeEach(() => {
  localStorage.clear();
  for (const mock of Object.values(mocks)) mock.mockReset();
  mocks.gitStatus.mockResolvedValue({ files: [] });
  mocks.sessionGitStatus.mockResolvedValue({ files: [] });
  mocks.terminalStart.mockResolvedValue("term-1");
  mocks.sessionTerminalStart.mockResolvedValue("term-2");
  workbench.load("/a");
  workbench.dispatch({ type: "ideTether", pinned: "" });
  workbench.dispatch({ type: "ideCheckout", checkout: { ...WORKTREE } });
});

afterEach(() => {
  workbench.load("");
  localStorage.clear();
});

// M3-I3T-IR-F01: `useWorkbenchRoute` loads the store in a layout effect, so the first render of a new
// project still carries the previous project's IDE state. Reading through it would name, and start a
// shell in, the previous project's session, which Core refuses: the IDE works on the project checkout
// until the store holds this project.
describe("useIdeController across a project switch", () => {
  it("works on the project checkout while the store still holds the previous project", async () => {
    // Rendered for project B while the store is still loaded on A, whose IDE is tethered to A's worktree.
    const { result } = setup("/b", stateOnWorktree());

    expect(result.current.checkout.key).toBe("");
    expect(result.current.endpoint.key).toBe("");

    await act(async () => {
      await result.current.endpoint.startTerminal(80, 24);
    });
    expect(mocks.sessionTerminalStart).not.toHaveBeenCalled();
    expect(mocks.terminalStart).toHaveBeenCalledWith("", 80, 24);
    expect(mocks.sessionGitStatus).not.toHaveBeenCalled();
  });

  it("works on the stored checkout once the store holds this project", async () => {
    workbench.load("/b");
    workbench.dispatch({ type: "ideTether", pinned: "" });
    workbench.dispatch({ type: "ideCheckout", checkout: { ...WORKTREE } });
    const { result } = setup("/b", stateOnWorktree());

    expect(result.current.checkout).toEqual(WORKTREE);
    expect(result.current.endpoint.key).toBe(WORKTREE.key);
    await act(async () => {
      await result.current.endpoint.startTerminal(80, 24);
    });
    expect(mocks.sessionTerminalStart).toHaveBeenCalledWith("s-a", 80, 24);
    expect(mocks.terminalStart).not.toHaveBeenCalled();
  });
});

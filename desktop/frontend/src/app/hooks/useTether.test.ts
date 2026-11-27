import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SessionRuntime } from "../../types";
import { workbench } from "../../workbench/store/store";
import { PROJECT_CHECKOUT } from "../../workbench/store/types";

const mocks = vi.hoisted(() => ({ sessionRuntime: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { sessionRuntime: mocks.sessionRuntime } }));

import { loadCheckoutChoices, useTether } from "./useTether";

const WORKTREE: SessionRuntime = { kind: "worktree", path: "/repo/.lumencortex/worktrees/s1", branch: "lc/s1" };

function pin(sessionId: string | null) {
  act(() => workbench.dispatch({ type: "ideTether", pinned: sessionId }));
}

function setup(intent: string) {
  return renderHook(({ intent: wanted }: { intent: string }) => useTether("/repo", wanted), { initialProps: { intent } });
}

const settle = () => act(async () => { await Promise.resolve(); await Promise.resolve(); });

beforeEach(() => {
  localStorage.clear();
  workbench.load("/repo");
  mocks.sessionRuntime.mockReset();
});

afterEach(() => {
  workbench.load("");
  localStorage.clear();
});

describe("useTether", () => {
  // DESIGN §4.4: a borrowed worktree is reached through its owner, so Git writes are not refused.
  it("brings the session's worktree to the front, reached through its owner", async () => {
    mocks.sessionRuntime.mockResolvedValue({ ...WORKTREE, owner: "parent" });
    pin("child");
    const { result } = setup("child");
    await settle();
    expect(mocks.sessionRuntime).toHaveBeenCalledWith("child");
    expect(workbench.getState().ide.checkout).toEqual({ key: WORKTREE.path, session: "parent", branch: "lc/s1" });
    expect(result.current.error).toBe("");
  });

  it("uses the project checkout for a local session", async () => {
    act(() => workbench.dispatch({ type: "ideCheckout", checkout: { key: WORKTREE.path, session: "s0", branch: "x" } }));
    mocks.sessionRuntime.mockResolvedValue({ kind: "local", path: "/repo" });
    pin("s1");
    setup("s1");
    await settle();
    expect(workbench.getState().ide.checkout).toEqual(PROJECT_CHECKOUT);
  });

  // The screen never names one checkout while the IDE works on another: a failed read leaves the
  // checkout in front as it is and says why; a retry that succeeds clears the warning.
  it("keeps the checkout in front and reports why when the session cannot be read", async () => {
    const before = { key: "/repo/.lumencortex/worktrees/s0", session: "s0", branch: "lc/s0" };
    act(() => workbench.dispatch({ type: "ideCheckout", checkout: before }));
    mocks.sessionRuntime.mockRejectedValueOnce(new Error("session not found"));
    pin("gone");
    const { result } = setup("gone");
    await settle();
    expect(workbench.getState().ide.checkout).toEqual(before);
    expect(result.current.error).toBe("session not found");

    mocks.sessionRuntime.mockResolvedValueOnce(WORKTREE);
    await act(async () => result.current.retry());
    await settle();
    expect(result.current.error).toBe("");
    expect(workbench.getState().ide.checkout.key).toBe(WORKTREE.path);
  });

  // Two agents: the person moves from s1 to s2 before s1's read returns. s1's late answer must not
  // bring s1's worktree to the front over s2's.
  it("drops an answer for an intent that has since changed", async () => {
    let answerS1: (runtime: SessionRuntime) => void = () => {};
    mocks.sessionRuntime.mockImplementation((id: string) =>
      id === "s1" ? new Promise<SessionRuntime>((resolve) => { answerS1 = resolve; }) : Promise.resolve({ kind: "worktree", path: "/wt/s2", branch: "lc/s2" }));
    pin("s1");
    const { rerender } = setup("s1");
    pin("s2");
    rerender({ intent: "s2" });
    await settle();
    expect(workbench.getState().ide.checkout.key).toBe("/wt/s2");
    await act(async () => answerS1(WORKTREE));
    expect(workbench.getState().ide.checkout.key).toBe("/wt/s2");
  });

  it("pinned to the project checkout, asks Core nothing", async () => {
    act(() => workbench.dispatch({ type: "ideCheckout", checkout: { key: "/wt/x", session: "x", branch: "" } }));
    pin("");
    setup("");
    await settle();
    expect(mocks.sessionRuntime).not.toHaveBeenCalled();
    expect(workbench.getState().ide.checkout).toEqual(PROJECT_CHECKOUT);
  });
});

describe("loadCheckoutChoices", () => {
  // A borrower and its owner share one worktree: it is offered once. Local sessions and sessions that
  // cannot be read are not offered (the project checkout always is).
  it("offers each worktree once and skips local and unreadable sessions", async () => {
    mocks.sessionRuntime.mockImplementation(async (id: string) => {
      if (id === "local") return { kind: "local", path: "/repo" };
      if (id === "broken") throw new Error("gone");
      return { ...WORKTREE, owner: "owner" };
    });
    const choices = await loadCheckoutChoices(["owner", "local", "borrower", "broken"]);
    expect(choices).toEqual([{ session: "owner", checkout: { key: WORKTREE.path, session: "owner", branch: "lc/s1" } }]);
  });
});

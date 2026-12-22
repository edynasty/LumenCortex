import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorktreeInspection } from "../../types";
import { workbench } from "../../workbench/store/store";
import { PROJECT_CHECKOUT } from "../../workbench/store/types";

const mocks = vi.hoisted(() => ({ inspectSessionWorktree: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { inspectSessionWorktree: mocks.inspectSessionWorktree } }));

import { loadCheckoutChoices, useTether } from "./useTether";

const WORKTREE = { sessionId: "s1", runtimeKind: "worktree", role: "owner", checkoutIdentity: "sha256:" + "a".repeat(64), branch: "lc/s1", exists: true, registered: true, branchExists: true } satisfies WorktreeInspection;
const OTHER = { ...WORKTREE, sessionId: "s2", branch: "lc/s2", checkoutIdentity: "sha256:" + "b".repeat(64) };

function pin(sessionId: string | null) {
  act(() => workbench.dispatch({ type: "ideTether", pinned: sessionId }));
}

function setup(intent: string) {
  return renderHook(({ intent: wanted }: { intent: string }) => useTether("/repo", wanted, "Checkout unavailable"), { initialProps: { intent } });
}

const settle = () => act(async () => { await Promise.resolve(); await Promise.resolve(); });

beforeEach(() => {
  localStorage.clear();
  workbench.load("/repo");
  mocks.inspectSessionWorktree.mockReset();
});

afterEach(() => {
  workbench.load("");
  localStorage.clear();
});

describe("useTether", () => {
  // DESIGN §4.4: a borrowed worktree is reached through its owner, so Git writes are not refused.
  it("brings the session's worktree to the front, reached through its owner", async () => {
    mocks.inspectSessionWorktree.mockImplementation(async (id) => id === "child"
      ? { ...WORKTREE, sessionId: "child", role: "borrower", owner: "parent", checkoutIdentity: undefined }
      : { ...WORKTREE, sessionId: "parent" });
    pin("child");
    const { result } = setup("child");
    await settle();
    expect(mocks.inspectSessionWorktree).toHaveBeenCalledWith("child");
    expect(workbench.getState().ide.checkout).toEqual({ key: WORKTREE.checkoutIdentity, session: "parent", branch: "lc/s1" });
    expect(result.current.error).toBe("");
  });

  it("uses the project checkout for a local session", async () => {
    act(() => workbench.dispatch({ type: "ideCheckout", checkout: { key: WORKTREE.checkoutIdentity, session: "s0", branch: "x" } }));
    mocks.inspectSessionWorktree.mockResolvedValue({ runtimeKind: "local" });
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
    mocks.inspectSessionWorktree.mockRejectedValueOnce(new Error("session not found"));
    pin("gone");
    const { result } = setup("gone");
    await settle();
    expect(workbench.getState().ide.checkout).toEqual(before);
    expect(result.current.error).toBe("session not found");

    mocks.inspectSessionWorktree.mockResolvedValueOnce(WORKTREE);
    await act(async () => result.current.retry());
    await settle();
    expect(result.current.error).toBe("");
    expect(workbench.getState().ide.checkout.key).toBe(WORKTREE.checkoutIdentity);
  });

  // Two agents: the person moves from s1 to s2 before s1's read returns. s1's late answer must not
  // bring s1's worktree to the front over s2's.
  it("drops an answer for an intent that has since changed", async () => {
    const { promise, resolve } = Promise.withResolvers<WorktreeInspection>();
    mocks.inspectSessionWorktree.mockImplementation((id: string) => id === "s1" ? promise : Promise.resolve(OTHER));
    pin("s1");
    const { rerender } = setup("s1");
    pin("s2");
    rerender({ intent: "s2" });
    await settle();
    expect(workbench.getState().ide.checkout.key).toBe(OTHER.checkoutIdentity);
    await act(async () => resolve(WORKTREE));
    expect(workbench.getState().ide.checkout.key).toBe(OTHER.checkoutIdentity);
  });

  it("does not route an unidentified worktree to the project checkout", async () => {
    const before = { key: OTHER.checkoutIdentity, session: "s2", branch: OTHER.branch };
    act(() => workbench.dispatch({ type: "ideCheckout", checkout: before }));
    mocks.inspectSessionWorktree.mockResolvedValue({ ...WORKTREE, checkoutIdentity: undefined });
    pin("s1");
    const { result } = setup("s1");
    await settle();
    expect(workbench.getState().ide.checkout).toEqual(before);
    expect(result.current.error).toBe("Checkout unavailable");
  });

  it("pinned to the project checkout, asks Core nothing", async () => {
    act(() => workbench.dispatch({ type: "ideCheckout", checkout: { key: "/wt/x", session: "x", branch: "" } }));
    pin("");
    setup("");
    await settle();
    expect(mocks.inspectSessionWorktree).not.toHaveBeenCalled();
    expect(workbench.getState().ide.checkout).toEqual(PROJECT_CHECKOUT);
  });
});

describe("loadCheckoutChoices", () => {
  // A borrower and its owner share one worktree: it is offered once. Local sessions and sessions that
  // cannot be read are not offered (the project checkout always is).
  it("offers each worktree once and skips local and unreadable sessions", async () => {
    mocks.inspectSessionWorktree.mockImplementation(async (id: string) => {
      if (id === "local") return { runtimeKind: "local" };
      if (id === "broken") throw new Error("gone");
      if (id === "borrower") return { ...WORKTREE, sessionId: id, role: "borrower", owner: "owner", checkoutIdentity: undefined };
      return { ...WORKTREE, sessionId: id };
    });
    const choices = await loadCheckoutChoices(["owner", "local", "borrower", "broken"]);
    expect(choices).toEqual([{ session: "owner", checkout: { key: WORKTREE.checkoutIdentity, session: "owner", branch: "lc/s1" } }]);
  });
});

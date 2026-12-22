import { describe, expect, it } from "vitest";
import type { WorktreeInspection } from "../types";
import { buildBoundWorktreeCleanup, discardAllowedForRole, worktreeCleanupChoices } from "./worktree-cleanup";

const owner: WorktreeInspection = {
  sessionId: "s1",
  role: "owner",
  checkoutIdentity: "sha256:" + "a".repeat(64),
  branch: "lumencortex/s1",
  exists: true,
  registered: true,
  branchExists: true,
  head: "abc123",
  statusDigest: "sha256:d1",
};

const kinds = (inspection: WorktreeInspection, mode: "remove" | "delete" = "remove") =>
  worktreeCleanupChoices(inspection, mode).map((choice) => choice.kind);

describe("worktreeCleanupChoices", () => {
  it("offers only the safe default when nothing would be lost", () => {
    expect(worktreeCleanupChoices(owner, "remove")).toEqual([{ kind: "default", cleanup: {} }]);
  });

  it("offers no destructive choice when the Host withheld part of the witness", () => {
    expect(kinds({ ...owner, incomplete: true, statusDigest: undefined }, "delete")).toEqual([]);
    expect(kinds({ ...owner, incomplete: true, role: undefined }, "delete")).toEqual([]);
  });

  it("never offers the default or keep-branch over uncommitted changes", () => {
    expect(kinds({ ...owner, dirtyFiles: ["draft.txt"] })).toEqual(["discard"]);
    expect(kinds({ ...owner, dirtyFiles: ["draft.txt"], unappliedCommits: ["c1"] })).toEqual(["discard"]);
  });

  it("offers keep-branch before discard for unapplied commits or ignored files", () => {
    expect(kinds({ ...owner, unappliedCommits: ["c1"] })).toEqual(["keepBranch", "discard"]);
    expect(kinds({ ...owner, ignoredFiles: [".env"] })).toEqual(["keepBranch", "discard"]);
  });

  it("binds a discard to the inspected HEAD and status digest", () => {
    const discard = worktreeCleanupChoices({ ...owner, dirtyFiles: ["draft.txt"] }, "remove")[0];
    expect(discard.cleanup).toEqual({ discard: { expectHead: "abc123", expectStatusDigest: "sha256:d1" } });
  });

  it("does not offer a discard it cannot bind to a HEAD", () => {
    expect(kinds({ ...owner, head: undefined, unappliedCommits: ["c1"] })).toEqual(["keepBranch"]);
  });

  it("lets a borrower only unbind and an uncertain binding only be retained", () => {
    expect(kinds({ ...owner, role: "borrower", dirtyFiles: ["x"] })).toEqual(["default"]);
    expect(worktreeCleanupChoices({ ...owner, role: "uncertain", uncertain: "branch switched" }, "remove"))
      .toEqual([{ kind: "keepBranch", cleanup: { keepBranch: true } }]);
  });

  it("deletes a session without a worktree but has nothing to remove", () => {
    const local: WorktreeInspection = { sessionId: "s2", exists: false, registered: false, branchExists: false };
    expect(kinds(local, "delete")).toEqual(["default"]);
    expect(kinds(local, "remove")).toEqual([]);
  });
});

describe("buildBoundWorktreeCleanup", () => {
  const inspected = {
    workspace: "/ws-a",
    workspaceGen: 7,
    sessionId: "s1",
    checkoutIdentity: owner.checkoutIdentity!,
    inspectionToken: "wtinsp-7-1",
    role: "owner" as const,
    head: "abc123",
    statusDigest: "sha256:d1",
  };

  it("carries the inspected HEAD and status digest so the backend can refuse a target that was not shown", () => {
    expect(buildBoundWorktreeCleanup({}, "remove", { mode: "remove", sessionId: "s1" }, inspected, "/ws-a", 7)).toEqual({
      expectedWorkspace: "/ws-a",
      expectedWorkspaceGeneration: 7,
      expectedCheckoutIdentity: owner.checkoutIdentity,
      expectedOperation: "remove",
      inspectionToken: "wtinsp-7-1",
      expectedHead: "abc123",
      expectedStatusDigest: "sha256:d1",
    });
  });

  it("adds no HEAD or digest for a local session, whose inspection has neither", () => {
    const local = { ...inspected, checkoutIdentity: "", role: "" as const, head: "", statusDigest: "" };
    const bound = buildBoundWorktreeCleanup({}, "delete", { mode: "delete", sessionId: "s1" }, local, "/ws-a", 7);
    expect(bound.expectedHead).toBeUndefined();
    expect(bound.expectedStatusDigest).toBeUndefined();
    expect(bound.expectedOperation).toBe("delete");
  });
});

describe("discardAllowedForRole", () => {
  it("allows a discard only for an owner checkout", () => {
    expect(discardAllowedForRole("owner")).toBe(true);
    expect(discardAllowedForRole("borrower")).toBe(false);
    expect(discardAllowedForRole("uncertain")).toBe(false);
    expect(discardAllowedForRole("")).toBe(false);
    expect(discardAllowedForRole(undefined)).toBe(false);
  });
});

describe("worktreeCleanupChoices role gating", () => {
  it("never offers a discard for a non-owner target even when Core reports a head", () => {
    const borrower = { ...owner, role: "borrower" as const, unappliedCommits: ["c1"] };
    expect(worktreeCleanupChoices(borrower, "remove").map((c) => c.kind)).toEqual(["default"]);
    const uncertain = { ...owner, role: "uncertain" as const, unappliedCommits: ["c1"] };
    expect(worktreeCleanupChoices(uncertain, "remove").map((c) => c.kind)).toEqual(["keepBranch"]);
  });
});

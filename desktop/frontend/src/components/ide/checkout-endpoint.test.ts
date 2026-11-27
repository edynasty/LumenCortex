import { beforeEach, describe, expect, it, vi } from "vitest";
import type { DirListing } from "../../types";

const mocks = vi.hoisted(() => ({ sessionListDir: vi.fn() }));
vi.mock("../../lib/bridge", () => ({ bridge: { sessionListDir: mocks.sessionListDir } }));

import { checkoutEndpoint } from "./checkout-endpoint";

const entry = (name: string, kind: "dir" | "file") => ({ name, path: name, kind });

describe("checkoutEndpoint", () => {
  beforeEach(() => mocks.sessionListDir.mockReset());

  // A worktree's root holds a `.git` file (Core omits only a `.git` directory): Git's pointer to the main
  // repository, not part of the checkout. It is hidden at the root only; a `.git` deeper down is listed.
  it("hides the worktree's .git pointer at the root and nothing else", async () => {
    const root: DirListing = { path: "", entries: [entry(".git", "file"), entry(".github", "dir"), entry("go.mod", "file")], truncated: false };
    const nested: DirListing = { path: "fixtures", entries: [entry(".git", "file")], truncated: false };
    mocks.sessionListDir.mockImplementation(async (_session: string, path: string) => (path === "" ? root : nested));
    const endpoint = checkoutEndpoint({ key: "/wt/a", session: "a" });

    expect((await endpoint.listDir("")).entries.map((item) => item.name)).toEqual([".github", "go.mod"]);
    expect((await endpoint.listDir("fixtures")).entries.map((item) => item.name)).toEqual([".git"]);
    expect(mocks.sessionListDir).toHaveBeenCalledWith("a", "");
  });
});

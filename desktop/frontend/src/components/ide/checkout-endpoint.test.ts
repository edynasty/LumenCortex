import { beforeEach, describe, expect, it, vi } from "vitest";
import type { DirListing } from "../../types";

const PROJECT_CALLS = ["listDir", "readWorkspaceFile", "searchText", "findFiles", "revealInFinder", "terminalStart", "gitStatus"] as const;
const SESSION_CALLS = ["sessionListDir", "sessionReadWorkspaceFile", "sessionSearchText", "sessionFindFiles", "sessionRevealInFinder", "sessionTerminalStart", "sessionGitStatus"] as const;
const mocks = vi.hoisted(() => ({ bridge: {} as Record<string, ReturnType<typeof vi.fn>> }));
vi.mock("../../lib/bridge", () => ({ bridge: mocks.bridge }));

import { checkoutEndpoint } from "./checkout-endpoint";

const entry = (name: string, kind: "dir" | "file") => ({ name, path: name, kind });
const empty: DirListing = { path: "", entries: [], truncated: false };

/** Every call a view makes through an endpoint, once. */
async function callEverything(checkout: { key: string; session: string }) {
  const endpoint = checkoutEndpoint(checkout);
  await endpoint.listDir("");
  await endpoint.readFile("README.md");
  await endpoint.searchText("needle", "", 10);
  await endpoint.findFiles("main", "", 10);
  await endpoint.reveal("README.md");
  await endpoint.startTerminal(80, 24);
  await endpoint.git.status();
}

const called = (names: readonly string[]) => names.filter((name) => mocks.bridge[name].mock.calls.length > 0);

describe("checkoutEndpoint", () => {
  beforeEach(() => {
    for (const name of [...PROJECT_CALLS, ...SESSION_CALLS]) mocks.bridge[name] = vi.fn(async () => empty);
  });

  // A worktree's root holds a `.git` file (Core omits only a `.git` directory): Git's pointer to the main
  // repository, not part of the checkout. It is hidden at the root only; a `.git` deeper down is listed.
  it("hides the worktree's .git pointer at the root and nothing else", async () => {
    const root: DirListing = { path: "", entries: [entry(".git", "file"), entry(".github", "dir"), entry("go.mod", "file")], truncated: false };
    const nested: DirListing = { path: "fixtures", entries: [entry(".git", "file")], truncated: false };
    mocks.bridge.sessionListDir.mockImplementation(async (_session: string, path: string) => (path === "" ? root : nested));
    const endpoint = checkoutEndpoint({ key: "/wt/a", session: "a" });

    expect((await endpoint.listDir("")).entries.map((item) => item.name)).toEqual([".github", "go.mod"]);
    expect((await endpoint.listDir("fixtures")).entries.map((item) => item.name)).toEqual([".git"]);
    expect(mocks.bridge.sessionListDir).toHaveBeenCalledWith("a", "");
  });

  // AC-I-32 (I3T-IR-O05): a worktree is reached only through its session's calls, the project checkout
  // only through the project-scoped ones; no view can land on the other checkout by calling the wrong one.
  it("sends every call of a worktree through its session and none to the project", async () => {
    await callEverything({ key: "/wt/a", session: "a" });
    expect(called(SESSION_CALLS)).toEqual([...SESSION_CALLS]);
    expect(called(PROJECT_CALLS)).toEqual([]);
    for (const name of SESSION_CALLS) expect(mocks.bridge[name].mock.calls[0][0]).toBe("a");
  });

  it("sends every call of the project checkout to the project and none through a session", async () => {
    await callEverything({ key: "", session: "" });
    expect(called(PROJECT_CALLS)).toEqual([...PROJECT_CALLS]);
    expect(called(SESSION_CALLS)).toEqual([]);
  });

  // I3T-IR-O03: the identity decides. A worktree named without its session reaches Core with an empty
  // session id, which Core refuses, instead of quietly reading the project checkout.
  it("never turns a worktree without a session into the project checkout", async () => {
    await callEverything({ key: "/wt/a", session: "" });
    expect(called(PROJECT_CALLS)).toEqual([]);
  });
});

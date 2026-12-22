/*
 * Agents -> IDE (CP-F09): the target checkout comes from Core, the file is read there first, a user pin
 * elsewhere is never overridden without asking, and another checkout's file opens only among that
 * checkout's editors. The IDE tether is real (useTether); only the bridge is a stub.
 */
import { act, renderHook } from "@testing-library/react";
import { useSyncExternalStore } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";
import type { FileRead, WorktreeInspection } from "../../types";
import { workbench } from "../../workbench/store/store";
import { activeGroup } from "../../workbench/store/ide-reducer";
import { editorPath } from "../../workbench/ide/resources";

const mocks = vi.hoisted(() => ({
  inspectSessionWorktree: vi.fn(),
  readWorkspaceFile: vi.fn(),
  sessionReadWorkspaceFile: vi.fn(),
}));
vi.mock("../../lib/bridge", () => ({ bridge: mocks }));

import { useIdeNavigate } from "./useIdeNavigate";
import { tetherIntent, useTether } from "./useTether";

const labels = copy.en;
const TREE = "sha256:" + "a".repeat(64);
const local = { runtimeKind: "local" as const, exists: false, registered: false, branchExists: false };
const inspections: Record<string, WorktreeInspection> = {
  s1: { ...local, sessionId: "s1" },
  s2: { sessionId: "s2", runtimeKind: "worktree", role: "owner", checkoutIdentity: TREE, branch: "lc/s2", exists: true, registered: true, branchExists: true },
};
const file = (path: string, revision = "r1"): FileRead => ({ file: { path, revision, size: 1, binary: false, content: "x", bom: false, eol: "lf" } });

function setup() {
  const onError = vi.fn();
  const onNotice = vi.fn();
  const hook = renderHook(() => {
    const state = useSyncExternalStore(workbench.subscribe, workbench.getState);
    const tether = useTether("/repo", tetherIntent(state.ide.tether), labels.ideNavNoCheckout);
    return useIdeNavigate({ workspace: "/repo", checkout: state.ide.checkout, tetherError: tether.error, labels, onError, onNotice });
  });
  return { ...hook, onError, onNotice };
}

const settle = () => act(async () => { for (let i = 0; i < 6; i += 1) await Promise.resolve(); });
const openPaths = () => activeGroup(workbench.getState().ide).editors.map((editor) => editorPath(editor.ref));

beforeEach(() => {
  localStorage.clear();
  workbench.load("/repo");
  mocks.inspectSessionWorktree.mockReset().mockImplementation(async (id: string) => inspections[id]);
  mocks.readWorkspaceFile.mockReset().mockImplementation(async (path: string) => file(path));
  mocks.sessionReadWorkspaceFile.mockReset().mockImplementation(async (_session: string, path: string) => file(path));
});

afterEach(() => {
  workbench.load("");
  localStorage.clear();
});

describe("useIdeNavigate", () => {
  it("opens a file of the checkout in front at its line, without touching the tether", async () => {
    const { result } = setup();
    await settle();
    await act(() => result.current.navigate({ session: "s1", path: "src/a.go", line: 12 }));
    expect(workbench.getState().mode).toBe("ide");
    expect(workbench.getState().ide.tether.pinned).toBeNull();
    const editor = activeGroup(workbench.getState().ide).editors[0];
    expect(editorPath(editor.ref)).toBe("src/a.go");
    expect(editor.position).toEqual({ anchor: "L12" });
  });

  it("asks before leaving the user's pin, and opens among the target checkout's editors once it is in front", async () => {
    act(() => workbench.dispatch({ type: "ideTether", pinned: "" }));
    const { result } = setup();
    await settle();
    await act(() => result.current.navigate({ session: "s2", path: "b.go" }));
    expect(result.current.ask).toMatchObject({ from: labels.scmCheckout, to: "lc/s2" });
    expect(mocks.sessionReadWorkspaceFile).toHaveBeenCalledWith("s2", "b.go");
    expect(mocks.readWorkspaceFile).not.toHaveBeenCalled();
    expect(workbench.getState().ide.tether.pinned).toBe("");
    expect(openPaths()).toEqual([]);
    act(() => result.current.ask?.confirm());
    await settle();
    expect(workbench.getState().ide.tether.pinned).toBe("s2");
    expect(workbench.getState().ide.checkout.key).toBe(TREE);
    expect(openPaths()).toEqual(["b.go"]);
    // The project checkout's editors were put away untouched, not given the file.
    const stashed = workbench.getState().ide.stash.flatMap((entry) => entry.layout.groups.flatMap((group) => group.editors.map((editor) => editorPath(editor.ref))));
    expect(stashed).not.toContain("b.go");
  });

  // DT07-AUDIT-O01: the confirmation runs later, on a click; a newer navigation or another project in
  // the window since the question makes it stale, and it then changes nothing.
  it("a confirmation of an older question does nothing once a newer navigation started", async () => {
    act(() => workbench.dispatch({ type: "ideTether", pinned: "" }));
    const { result } = setup();
    await settle();
    await act(() => result.current.navigate({ session: "s2", path: "b.go" }));
    const stale = result.current.ask!.confirm;
    await act(() => result.current.navigate({ session: "s1", path: "src/a.go" }));
    act(() => stale());
    await settle();
    expect(workbench.getState().ide.tether.pinned).toBe("");
    expect(openPaths()).not.toContain("b.go");
  });

  it("a confirmation does nothing once the window shows another project", async () => {
    act(() => workbench.dispatch({ type: "ideTether", pinned: "" }));
    const { result } = setup();
    await settle();
    await act(() => result.current.navigate({ session: "s2", path: "b.go" }));
    const stale = result.current.ask!.confirm;
    act(() => workbench.load("/other"));
    act(() => stale());
    await settle();
    expect(workbench.project()).toBe("/other");
    expect(workbench.getState().ide.tether.pinned).toBeNull();
    expect(workbench.getState().mode).not.toBe("ide");
  });

  it("cancelling the question leaves the pin and the editors as they were", async () => {
    act(() => workbench.dispatch({ type: "ideTether", pinned: "" }));
    const { result } = setup();
    await settle();
    await act(() => result.current.navigate({ session: "s2", path: "b.go" }));
    act(() => result.current.cancelAsk());
    await settle();
    expect(result.current.ask).toBeNull();
    expect(workbench.getState().ide.tether.pinned).toBe("");
    expect(openPaths()).toEqual([]);
  });

  it("opens nothing when Core does not read the path in that checkout, and says why", async () => {
    mocks.readWorkspaceFile.mockResolvedValue({ problem: "refused" } satisfies FileRead);
    const { result, onError } = setup();
    await settle();
    await act(() => result.current.navigate({ session: "s1", path: ".lumencortex/db" }));
    expect(onError).toHaveBeenCalledWith(labels.ideNavUnreadable.replace("{path}", ".lumencortex/db").replace("{reason}", labels.ideFileRefused));
    expect(openPaths()).toEqual([]);
    expect(workbench.getState().mode).not.toBe("ide");
  });

  it.each([
    ["worktree_missing", labels.ideFileWorktreeMissing],
    ["worktree_not_ready", labels.ideFileWorktreeNotReady],
    ["worktree_unavailable", labels.ideFileWorktreeUnavailable],
  ] as const)("reports %s without opening the project copy", async (problem, title) => {
    mocks.sessionReadWorkspaceFile.mockResolvedValue({ problem } satisfies FileRead);
    const { result, onError } = setup();
    await settle();
    await act(() => result.current.navigate({ session: "s2", path: "a.go" }));
    expect(onError).toHaveBeenCalledWith(labels.ideNavUnreadable.replace("{path}", "a.go").replace("{reason}", title));
    expect(mocks.readWorkspaceFile).not.toHaveBeenCalled();
    expect(openPaths()).toEqual([]);
  });

  it("opens a quote's file without its lines when the revision moved, and says so", async () => {
    mocks.readWorkspaceFile.mockResolvedValue(file("a.go", "r2"));
    const { result, onNotice } = setup();
    await settle();
    await act(() => result.current.navigate({ checkoutKey: "", path: "a.go", line: 30, revision: "r1" }));
    expect(onNotice).toHaveBeenCalledWith({ text: labels.ideNavChanged.replace("{path}", "a.go") });
    const editor = activeGroup(workbench.getState().ide).editors[0];
    expect(editorPath(editor.ref)).toBe("a.go");
    expect(editor.position?.anchor).toBeUndefined();
  });

  it("refuses a quote's checkout no open session works in", async () => {
    const { result, onError } = setup();
    await settle();
    await act(() => result.current.navigate({ checkoutKey: "/elsewhere/tree", path: "a.go" }));
    expect(onError).toHaveBeenCalledWith(labels.ideNavNoCheckout);
    expect(openPaths()).toEqual([]);
  });
});

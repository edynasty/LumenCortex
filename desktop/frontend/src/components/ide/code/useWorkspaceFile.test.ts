import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fakeEndpoint } from "../../../test/fake-endpoint";
import type { FileRead, WorkspaceFile } from "../../../types";
import type { CheckoutEndpoint } from "../checkout-endpoint";
import { forgetFileReads, useWorkspaceFile } from "./useWorkspaceFile";

const mocks = vi.hoisted(() => ({ listeners: [] as Array<(event: unknown) => void> }));
vi.mock("../../../lib/bridge", () => ({
  onRuntimeEvent: (callback: (event: unknown) => void) => {
    mocks.listeners.push(callback);
    return () => {
      mocks.listeners = mocks.listeners.filter((listener) => listener !== callback);
    };
  },
}));

const fileAt = (path: string, revision: string, content: string): WorkspaceFile => ({ path, revision, size: content.length, binary: false, content, bom: false, eol: "lf" });

function setup(readFile: (path: string) => Promise<FileRead>, path = "src/a.ts", endpoint: CheckoutEndpoint = fakeEndpoint("", { readFile })) {
  return renderHook(
    ({ path: shown, revision }: { path: string; revision: number }) => useWorkspaceFile({ workspace: "/repo", endpoint, path: shown, revision }),
    { initialProps: { path, revision: 1 } },
  );
}

describe("useWorkspaceFile (module-3-ide AC-I-43, AC-I-44)", () => {
  beforeEach(() => {
    forgetFileReads();
    mocks.listeners = [];
  });
  afterEach(() => vi.restoreAllMocks());

  // The editor restores its cursor, scroll and selection only when the state object changes; an answer
  // at the revision already shown must not hand it a new one.
  it("keeps the shown state when the file is read again at the same revision, and replaces it at a new one", async () => {
    const readFile = vi.fn<(path: string) => Promise<FileRead>>()
      .mockResolvedValueOnce({ file: fileAt("src/a.ts", "r1", "one\n") })
      .mockResolvedValueOnce({ file: fileAt("src/a.ts", "r1", "one\n") })
      .mockResolvedValueOnce({ file: fileAt("src/a.ts", "r2", "two\n") });
    const { result, rerender } = setup(readFile);
    expect(result.current.state).toEqual({ status: "loading" });
    await act(async () => {});
    const shown = result.current.state;
    expect(shown).toMatchObject({ status: "ready", file: { revision: "r1", content: "one\n" } });

    rerender({ path: "src/a.ts", revision: 2 });
    await act(async () => {});
    expect(readFile).toHaveBeenCalledTimes(2);
    expect(result.current.state).toBe(shown);

    rerender({ path: "src/a.ts", revision: 3 });
    await act(async () => {});
    expect(result.current.state).toMatchObject({ status: "ready", file: { revision: "r2", content: "two\n" } });
  });

  it("reads again when Core commits an edit to the same path, not to another one", async () => {
    const readFile = vi.fn<(path: string) => Promise<FileRead>>()
      .mockResolvedValueOnce({ file: fileAt("src/a.ts", "r1", "one\n") })
      .mockResolvedValueOnce({ file: fileAt("src/a.ts", "r2", "by the agent\n") });
    const { result } = setup(readFile);
    await act(async () => {});

    await act(async () => mocks.listeners.forEach((listener) => listener({ type: "edit.committed", data: { path: "src/b.ts", newRev: "x" } })));
    expect(readFile).toHaveBeenCalledTimes(1);

    await act(async () => mocks.listeners.forEach((listener) => listener({ type: "edit.committed", data: { path: "src/a.ts", newRev: "r2" } })));
    expect(readFile).toHaveBeenCalledTimes(2);
    expect(result.current.state).toMatchObject({ status: "ready", file: { content: "by the agent\n" } });
  });

  // A file deleted on disk while its tab is open: Core says not_found; the tab stays and says so.
  it("turns a deleted file into Core's reason", async () => {
    const readFile = vi.fn<(path: string) => Promise<FileRead>>()
      .mockResolvedValueOnce({ file: fileAt("src/a.ts", "r1", "one\n") })
      .mockResolvedValueOnce({ problem: "not_found" });
    const { result, rerender } = setup(readFile);
    await act(async () => {});
    rerender({ path: "src/a.ts", revision: 2 });
    await act(async () => {});
    expect(result.current.state).toEqual({ status: "problem", problem: "not_found" });
  });

  // Any other failure shows the message with Retry; it is not remembered, so Retry and the next
  // showing read again instead of painting the old error.
  it("shows a failed read with its message, and Retry reads again", async () => {
    const readFile = vi.fn<(path: string) => Promise<FileRead>>()
      .mockRejectedValueOnce(new Error("EACCES: permission denied"))
      .mockResolvedValueOnce({ file: fileAt("src/a.ts", "r1", "one\n") });
    const { result } = setup(readFile);
    await act(async () => {});
    expect(result.current.state).toEqual({ status: "error", message: "EACCES: permission denied" });

    await act(async () => result.current.reload());
    expect(readFile).toHaveBeenCalledTimes(2);
    expect(result.current.state).toMatchObject({ status: "ready", file: { revision: "r1" } });
  });

  // Two files in one editor slot: switching paints the other file's own last answer (or loading), never
  // the previous file's text under the new tab.
  it("never shows one file's text under another file's tab", async () => {
    let releaseB: (read: FileRead) => void = () => undefined;
    const readFile = vi.fn<(path: string) => Promise<FileRead>>((path) => path === "src/a.ts"
      ? Promise.resolve({ file: fileAt("src/a.ts", "ra", "A\n") })
      : new Promise<FileRead>((resolve) => { releaseB = resolve; }));
    const { result, rerender } = setup(readFile);
    await act(async () => {});
    expect(result.current.state).toMatchObject({ file: { path: "src/a.ts" } });

    rerender({ path: "src/b.ts", revision: 1 });
    expect(result.current.state).toEqual({ status: "loading" });
    await act(async () => releaseB({ file: fileAt("src/b.ts", "rb", "B\n") }));
    expect(result.current.state).toMatchObject({ file: { path: "src/b.ts", content: "B\n" } });

    // Back to a: its remembered read paints at once while it is read again.
    rerender({ path: "src/a.ts", revision: 1 });
    expect(result.current.state).toMatchObject({ status: "ready", file: { path: "src/a.ts", content: "A\n" } });
  });
});

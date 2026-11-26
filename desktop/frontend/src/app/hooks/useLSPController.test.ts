import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { LSPServerStatus } from "../../types";
import { useLSPController } from "./useLSPController";

const mocks = vi.hoisted(() => ({
  lspStatus: vi.fn(),
  startLSP: vi.fn(),
  stopLSP: vi.fn(),
  lspDiagnostics: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: mocks,
}));

const server = (language: string, state: string, pid?: number): LSPServerStatus => ({
  language, name: language, command: language, root: "/repo", state, pid,
});

const controller = (selectedSessionId: string, setError = vi.fn(), setBusy = vi.fn()) => renderHook(() => useLSPController({
  workspace: "/repo",
  selectedSessionId,
  busy: false,
  setBusy,
  setError,
}));

describe("useLSPController", () => {
  beforeEach(() => {
    localStorage.clear();
    mocks.lspStatus.mockReset();
    mocks.startLSP.mockReset();
    mocks.stopLSP.mockReset();
    mocks.lspDiagnostics.mockReset();
    mocks.lspStatus.mockResolvedValue([server("go", "idle", 42), server("python", "unavailable")]);
  });

  it("loads every server of the session's workspace and starts with parsed arguments", async () => {
    const setBusy = vi.fn();
    const setError = vi.fn();
    mocks.startLSP.mockResolvedValue({ running: true, pid: 99, pendingRequests: 0, diagnostics: 0 });
    const { result } = controller("session-1", setError, setBusy);

    await waitFor(() => expect(result.current.status.servers.map((item) => item.language)).toEqual(["go", "python"]));
    expect(mocks.lspStatus).toHaveBeenCalledWith("session-1");

    act(() => {
      result.current.setCommand("typescript-language-server");
      result.current.setArgs('--stdio --log-level "4 verbose"');
      result.current.setLanguage("typescript");
    });
    mocks.lspStatus.mockResolvedValue([server("go", "idle", 42), server("python", "unavailable"), server("typescript", "idle", 99)]);

    await act(async () => {
      await result.current.start();
    });

    expect(mocks.startLSP).toHaveBeenCalledWith("session-1", {
      name: "typescript-language-server",
      command: "typescript-language-server",
      args: ["--stdio", "--log-level", "4 verbose"],
      languageId: "typescript",
    });
    // Core answers a start with the started server alone; the list still holds all three.
    expect(result.current.status.servers.map((item) => item.language)).toEqual(["go", "python", "typescript"]);
    expect(setBusy).toHaveBeenNthCalledWith(1, true);
    expect(setBusy).toHaveBeenLastCalledWith(false);
  });

  it("reads a file's diagnostics from a listed server", async () => {
    const setError = vi.fn();
    mocks.lspDiagnostics.mockResolvedValue([{
      range: {
        start: { line: 1, character: 2 },
        end: { line: 1, character: 4 },
      },
      severity: 2,
      message: "warning",
    }]);
    const { result } = controller("session-2", setError);

    await waitFor(() => expect(result.current.status.servers).toHaveLength(2));

    act(() => result.current.setDiagnosticPath("src/main.ts"));
    await act(async () => {
      await result.current.refreshDiagnostics();
    });

    expect(mocks.lspDiagnostics).toHaveBeenCalledWith("session-2", "src/main.ts");
    expect(result.current.diagnostics).toHaveLength(1);
    expect(setError).toHaveBeenCalledWith("");
  });

  // Core starts the file's server for a host's diagnostics request; no server needs a process first.
  it("asks for a file's diagnostics while no server has a process yet, then re-reads the servers", async () => {
    mocks.lspStatus.mockResolvedValue([server("go", "stopped"), server("python", "unavailable")]);
    mocks.lspDiagnostics.mockResolvedValue([]);
    const { result } = controller("session-3");

    await waitFor(() => expect(result.current.status.servers).toHaveLength(2));
    const readsBefore = mocks.lspStatus.mock.calls.length;
    mocks.lspStatus.mockResolvedValue([server("go", "idle", 314), server("python", "unavailable")]);
    act(() => result.current.setDiagnosticPath("main.go"));
    await act(async () => {
      await result.current.refreshDiagnostics();
    });

    expect(mocks.lspDiagnostics).toHaveBeenCalledWith("session-3", "main.go");
    expect(mocks.lspStatus.mock.calls.length).toBeGreaterThan(readsBefore);
    expect(result.current.status.servers[0]).toMatchObject({ language: "go", state: "idle", pid: 314 });
  });

  it("does not ask a workspace whose catalogue lists no server for diagnostics", async () => {
    mocks.lspStatus.mockResolvedValue([]);
    const { result } = controller("session-4");

    await waitFor(() => expect(mocks.lspStatus).toHaveBeenCalledWith("session-4"));
    act(() => result.current.setDiagnosticPath("main.go"));
    await act(async () => {
      await result.current.refreshDiagnostics();
    });

    expect(mocks.lspDiagnostics).not.toHaveBeenCalled();
  });

  it("keeps a failed status read apart from a workspace without servers", async () => {
    mocks.lspStatus.mockRejectedValue(new Error("session not found"));
    const { result } = controller("missing");

    await waitFor(() => expect(result.current.status.error).toContain("session not found"));
    expect(result.current.status.servers).toEqual([]);
  });
});

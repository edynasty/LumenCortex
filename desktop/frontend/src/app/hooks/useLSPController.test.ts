import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { LSPServerStatus } from "../../types";
import { useLSPController } from "./useLSPController";

const mocks = vi.hoisted(() => ({
  lspStatus: vi.fn(),
  startLSP: vi.fn(),
  stopLSP: vi.fn(),
  lspDiagnosticsStatus: vi.fn(),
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
    mocks.lspDiagnosticsStatus.mockReset();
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
    mocks.lspDiagnosticsStatus.mockResolvedValue({
      state: "published",
      complete: true,
      diagnostics: [{
        range: {
          start: { line: 1, character: 2 },
          end: { line: 1, character: 4 },
        },
        severity: 2,
        message: "warning",
      }],
    });
    const { result } = controller("session-2", setError);

    await waitFor(() => expect(result.current.status.servers).toHaveLength(2));

    act(() => result.current.setDiagnosticPath("src/main.ts"));
    await act(async () => {
      await result.current.refreshDiagnostics();
    });

    expect(mocks.lspDiagnosticsStatus).toHaveBeenCalledWith("session-2", "src/main.ts", "go", true);
    expect(result.current.diagnostics).toHaveLength(1);
    expect(result.current.diagnosticsState).toBe("published");
    expect(setError).toHaveBeenCalledWith("");
  });

  it.each(["path", "language"] as const)("D-03: changing the diagnostic %s clears the previous file result without another read", async (field) => {
    mocks.lspDiagnosticsStatus.mockResolvedValueOnce({
      state: "published", complete: true, diagnostics: [{ severity: 1, message: "previous target" }],
    });
    const { result } = controller("session");
    await waitFor(() => expect(result.current.status.servers).toHaveLength(2));
    act(() => result.current.setDiagnosticPath("main.go"));
    await act(async () => { await result.current.refreshDiagnostics(); });
    expect(result.current.diagnosticsState).toBe("published");
    expect(result.current.diagnostics).toHaveLength(1);
    const statusReads = mocks.lspStatus.mock.calls.length;

    act(() => {
      if (field === "path") result.current.setDiagnosticPath("other.go");
      else result.current.setLanguage("python");
    });
    expect(result.current.diagnosticsState).toBe("");
    expect(result.current.diagnostics).toEqual([]);
    expect(mocks.lspDiagnosticsStatus).toHaveBeenCalledTimes(1);
    expect(mocks.lspStatus).toHaveBeenCalledTimes(statusReads);

    mocks.lspDiagnosticsStatus.mockResolvedValueOnce({ state: "clean", complete: true, diagnostics: [] });
    await act(async () => { await result.current.refreshDiagnostics(); });
    expect(mocks.lspDiagnosticsStatus).toHaveBeenLastCalledWith("session", field === "path" ? "other.go" : "main.go", field === "language" ? "python" : "go", true);
    expect(result.current.diagnosticsState).toBe("clean");
  });

  it.each(["answer", "error"] as const)("D-03: a late %s cannot settle after editing the diagnostic target and returning to it", async (outcome) => {
    const setError = vi.fn();
    const { promise, resolve, reject } = Promise.withResolvers<unknown>();
    mocks.lspDiagnosticsStatus.mockReturnValueOnce(promise);
    const { result } = controller("session", setError);
    await waitFor(() => expect(result.current.status.servers).toHaveLength(2));
    act(() => result.current.setDiagnosticPath("main.go"));
    let pending!: Promise<void>;
    act(() => { pending = result.current.refreshDiagnostics(); });
    const statusReads = mocks.lspStatus.mock.calls.length;
    act(() => result.current.setDiagnosticPath("other.go"));
    act(() => result.current.setDiagnosticPath("main.go"));
    setError.mockClear();
    await act(async () => {
      if (outcome === "answer") resolve({ state: "published", complete: true, diagnostics: [{ severity: 1, message: "late result" }] });
      else reject(new Error("late failure"));
      await pending;
    });
    expect(result.current.diagnosticsState).toBe("");
    expect(result.current.diagnostics).toEqual([]);
    expect(setError).not.toHaveBeenCalled();
    expect(mocks.lspStatus).toHaveBeenCalledTimes(statusReads);
    expect(mocks.lspDiagnosticsStatus).toHaveBeenCalledTimes(1);
  });

  // Reading diagnostics never starts a server; it surfaces not-running explicitly.
  it("reads a file's diagnostics without starting a server and reports its explicit state", async () => {
    mocks.lspStatus.mockResolvedValue([server("go", "stopped"), server("python", "unavailable")]);
    mocks.lspDiagnosticsStatus.mockResolvedValue({
      state: "not-running",
      complete: true,
      diagnostics: [],
    });
    const { result } = controller("session-3");

    await waitFor(() => expect(result.current.status.servers).toHaveLength(2));
    const readsBefore = mocks.lspStatus.mock.calls.length;
    act(() => result.current.setDiagnosticPath("main.go"));
    await act(async () => {
      await result.current.refreshDiagnostics();
    });

    expect(mocks.lspDiagnosticsStatus).toHaveBeenCalledWith("session-3", "main.go", "go", true);
    expect(mocks.lspStatus.mock.calls.length).toBeGreaterThan(readsBefore);
    expect(result.current.status.servers[0]).toMatchObject({ language: "go", state: "stopped" });
    expect(result.current.diagnosticsState).toBe("not-running");
  });

  it("does not ask a workspace whose catalogue lists no server for diagnostics", async () => {
    mocks.lspStatus.mockResolvedValue([]);
    const { result } = controller("session-4");

    await waitFor(() => expect(mocks.lspStatus).toHaveBeenCalledWith("session-4"));
    act(() => result.current.setDiagnosticPath("main.go"));
    await act(async () => {
      await result.current.refreshDiagnostics();
    });

    expect(mocks.lspDiagnosticsStatus).not.toHaveBeenCalled();
  });

  it("drops the previous workspace's late diagnostics, status and error after a switch", async () => {
    const setError = vi.fn();
    let answerDiagnostics: (value: unknown) => void = () => {};
    let failStatus: (err: Error) => void = () => {};
    const { result, rerender } = renderHook((props: { workspace: string; session: string }) => useLSPController({
      workspace: props.workspace, selectedSessionId: props.session, busy: false, setBusy: vi.fn(), setError,
    }), { initialProps: { workspace: "/repo-a", session: "session-a" } });
    await waitFor(() => expect(result.current.status.servers).toHaveLength(2));

    mocks.lspDiagnosticsStatus.mockImplementationOnce(() => new Promise((resolve) => { answerDiagnostics = resolve; }));
    act(() => result.current.setDiagnosticPath("main.go"));
    let pending: Promise<void> = Promise.resolve();
    act(() => { pending = result.current.refreshDiagnostics(); });
    await waitFor(() => expect(mocks.lspDiagnosticsStatus).toHaveBeenCalledWith("session-a", "main.go", "go", true));

    // B's first status read is still in flight when A's late answers arrive.
    mocks.lspStatus.mockImplementationOnce(() => new Promise((_, reject) => { failStatus = reject; }));
    rerender({ workspace: "/repo-b", session: "session-b" });
    await waitFor(() => expect(mocks.lspStatus).toHaveBeenLastCalledWith("session-b"));
    expect(result.current.status.servers).toEqual([]);
    const statusReadsBefore = mocks.lspStatus.mock.calls.length;
    setError.mockClear();

    await act(async () => {
      answerDiagnostics({ state: "published", complete: true, diagnostics: [{ severity: 1, message: "from A" }] });
      await pending;
    });
    expect(result.current.diagnostics).toEqual([]);
    expect(result.current.diagnosticsState).toBe("");
    // A's answer refreshes nothing on B's behalf and reports no error there.
    expect(mocks.lspStatus.mock.calls.length).toBe(statusReadsBefore);
    expect(setError).not.toHaveBeenCalledWith(expect.stringContaining("from A"));

    mocks.lspStatus.mockResolvedValue([server("rust", "idle", 7)]);
    await act(async () => { await result.current.refreshStatus(); });
    await act(async () => { failStatus(new Error("late failure of B's first read")); });
    expect(result.current.status).toEqual({ servers: [server("rust", "idle", 7)], error: "" });
  });

  it("keeps a failed status read apart from a workspace without servers", async () => {
    mocks.lspStatus.mockRejectedValue(new Error("session not found"));
    const { result } = controller("missing");

    await waitFor(() => expect(result.current.status.error).toContain("session not found"));
    expect(result.current.status.servers).toEqual([]);
  });
});

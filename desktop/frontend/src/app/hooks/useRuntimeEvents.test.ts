import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { RuntimeEvent } from "../../types";
import { useRuntimeEvents } from "./useRuntimeEvents";

const mocks = vi.hoisted(() => ({
  listener: null as ((event: RuntimeEvent) => void) | null,
  state: vi.fn(),
  watch: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: { state: mocks.state, watchSessionEvents: mocks.watch },
  onRuntimeEvent: (callback: (event: RuntimeEvent) => void) => {
    mocks.listener = callback;
    return () => { mocks.listener = null; };
  },
}));

const emit = (type: string, sessionId = "") => mocks.listener?.({ type, sessionId } as RuntimeEvent);

describe("useRuntimeEvents", () => {
  beforeEach(() => {
    mocks.listener = null;
    mocks.state.mockReset().mockResolvedValue({});
    mocks.watch.mockReset().mockResolvedValue(undefined);
  });

  // The daemon streams one session's events: the window watches the thread it shows, and a new
  // selection replaces the watch without a stop that could land after it.
  it("watches the selected thread's events and replaces the watch on a new selection", () => {
    const { rerender } = renderHook(({ selectedSessionId }) => useRuntimeEvents({
      selectedSessionId,
      setWorkspaceState: vi.fn(),
      refreshLSPStatus: vi.fn().mockResolvedValue(undefined),
      handleSessionRuntimeEvent: vi.fn(),
    }), { initialProps: { selectedSessionId: "session-1" } });
    rerender({ selectedSessionId: "session-2" });
    expect(mocks.watch.mock.calls).toEqual([["session-1"], ["session-2"]]);
  });

  it("refreshes the sidebar from Core when the title arrives after the turn", async () => {
    const setWorkspaceState = vi.fn();
    const snapshot = { sessions: [{ id: "session-1", title: "Port the parser" }] };
    mocks.state.mockResolvedValue(snapshot);
    renderHook(() => useRuntimeEvents({
      selectedSessionId: "session-1",
      setWorkspaceState,
      refreshLSPStatus: vi.fn(),
      handleSessionRuntimeEvent: vi.fn(),
    }));
    await act(async () => { emit("session.title", "session-1"); });
    expect(setWorkspaceState).toHaveBeenCalledWith(snapshot);
  });

  // Core changes a server's state on its own (an idle stop, a crash, an eviction) and says so with a
  // workspace-wide lsp.* event; the listed states must follow.
  it("re-reads the LSP servers on every language server lifecycle event", () => {
    const refreshLSPStatus = vi.fn().mockResolvedValue(undefined);
    renderHook(() => useRuntimeEvents({
      selectedSessionId: "session-1",
      setWorkspaceState: vi.fn(),
      refreshLSPStatus,
      handleSessionRuntimeEvent: vi.fn(),
    }));

    for (const type of ["lsp.started", "lsp.ready", "lsp.idle_stop", "lsp.crashed", "lsp.evicted", "lsp.unavailable", "lsp.stopped"]) {
      emit(type);
    }
    expect(refreshLSPStatus).toHaveBeenCalledTimes(7);

    emit("tool.end", "session-2");
    emit("message.delta", "session-1");
    expect(refreshLSPStatus).toHaveBeenCalledTimes(7);
    emit("tool.end", "session-1");
    expect(refreshLSPStatus).toHaveBeenCalledTimes(8);
  });
});

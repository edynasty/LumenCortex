import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { RuntimeEvent } from "../../types";
import { useRuntimeEvents } from "./useRuntimeEvents";

const mocks = vi.hoisted(() => ({
  listener: null as ((event: RuntimeEvent) => void) | null,
  state: vi.fn(),
}));

vi.mock("../../lib/bridge", () => ({
  bridge: { state: mocks.state },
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

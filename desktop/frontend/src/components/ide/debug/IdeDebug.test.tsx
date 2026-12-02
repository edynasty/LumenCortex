/*
 * The window's program debugging (useIdeDebug, module-4-debug DESIGN §3.7, §3.9–§3.11) over a debug
 * session's lifetime. Independent review D4-2b (D42b-IR-Fnn).
 */
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugHost, ProgramDebugSession, ProgramDebugState } from "../../../lib/program-debug-types";
import type { RuntimeEvent, Session } from "../../../types";
import { DebugHarness } from "../../../test/debug-harness";

const mocks = vi.hoisted(() => ({
  host: vi.fn(),
  state: vi.fn(),
  inspect: vi.fn(),
  stop: vi.fn(),
  listeners: new Set<(event: RuntimeEvent) => void>(),
}));

vi.mock("../../../lib/bridge", () => ({
  bridge: {
    programDebugHost: mocks.host,
    programDebugState: mocks.state,
    programDebugInspect: mocks.inspect,
    programDebugStop: mocks.stop,
  },
  onRuntimeEvent: (listener: (event: RuntimeEvent) => void) => {
    mocks.listeners.add(listener);
    return () => mocks.listeners.delete(listener);
  },
}));

const labels = copy.en;
const ROOT = "/repo";
const configured: ProgramDebugHost = {
  environment: false, discover: true, source: "setting",
  adapters: [{ id: "lldb", language: "c", available: true, version: "lldb-dap 19" }],
};
const openGrant = { enabled: true, allowAttach: false, allowEvaluate: false };
const conversations: Session[] = [{ id: "s1", createdAt: "", updatedAt: "", status: "idle", goal: "s1", runtime: { kind: "local" } }];

function debugSession(id: string, state: string, startedAt = "2026-11-28T05:20:00Z"): ProgramDebugSession {
  return {
    id, sessionId: "s1", adapterId: "lldb", state, owner: "human", epoch: 1, threadId: 1, stopEpoch: 1,
    stopReason: state === "stopped" ? "breakpoint" : undefined, startedAt, deadline: "", droppedOutput: 0,
  };
}

const listed = (...sessions: ProgramDebugSession[]) => mocks.state.mockResolvedValue({ adapters: [], sessions, grant: openGrant } satisfies ProgramDebugState);
const emit = (event: RuntimeEvent) => act(() => { mocks.listeners.forEach((listener) => listener(event)); });

beforeEach(() => {
  localStorage.clear();
  mocks.listeners.clear();
  for (const mock of [mocks.host, mocks.state, mocks.inspect, mocks.stop]) mock.mockReset();
  mocks.host.mockResolvedValue(configured);
  mocks.inspect.mockResolvedValue({ threads: [], truncated: false });
});

describe("the window's Stop dialog", () => {
  // D42b-IR-F01. The dialog was asked for one session. When that session ends by itself while the
  // dialog is up, the dialog goes; it must not come back on its own for the next session selected,
  // where Terminate would end a program nobody asked to stop.
  it("does not reopen by itself for the next session after the one it was asked for ended", async () => {
    listed(debugSession("d1", "stopped"));
    render(<DebugHarness workspace={ROOT} sessions={conversations} />);
    await userEvent.click(await screen.findByRole("button", { name: /^Stop/ }));
    expect(await screen.findByRole("button", { name: labels.rdStopTerminate })).toBeInTheDocument();

    // The program finishes on its own: Core reports the session closed.
    listed(debugSession("d1", "closed"));
    emit({ type: "debug.session.stopped", sessionId: "s1", seq: 1, at: "", data: { debugId: "d1", status: "closed" } });
    await waitFor(() => expect(screen.queryByRole("button", { name: labels.rdStopTerminate })).toBeNull());

    // A new session is the selected one (Core no longer lists d1).
    listed(debugSession("d2", "stopped", "2026-11-28T05:30:00Z"));
    emit({ type: "debug.session.started", sessionId: "s1", seq: 2, at: "", data: { debugId: "d2" } });
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(`${labels.rdStateStopped} · ${labels.rdReasonBreakpoint}`));
    await act(async () => { await Promise.resolve(); });
    expect(screen.queryByRole("button", { name: labels.rdStopTerminate })).toBeNull();
    expect(mocks.stop).not.toHaveBeenCalled();
  });
});

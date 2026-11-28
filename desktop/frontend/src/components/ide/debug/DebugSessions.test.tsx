/*
 * Run and Debug's debug sessions over their lifetime (module-4-debug DESIGN §3.2, §3.7, §3.8):
 * what a stop reports, a session Core drops after its adapter died, a host switch while an action
 * is in flight, and the project opened again. Independent review D4-2a (D42a-IR-F01–F05).
 */
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { noteProjectOpened } from "../../../lib/debug-discovery";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugHost, ProgramDebugSession, ProgramDebugState } from "../../../lib/program-debug-types";
import { toggleBreakpoint } from "../../../lib/program-breakpoints";
import type { RuntimeEvent, Session } from "../../../types";
import { PROJECT_CHECKOUT, type Checkout } from "../../../workbench/store/types";
import { DebugView } from "./DebugView";

const mocks = vi.hoisted(() => ({
  host: vi.fn(),
  state: vi.fn(),
  start: vi.fn(),
  breakpoints: vi.fn(),
  controlWait: vi.fn(),
  inspect: vi.fn(),
  stop: vi.fn(),
  listeners: new Set<(event: RuntimeEvent) => void>(),
}));

vi.mock("../../../lib/bridge", () => ({
  bridge: {
    programDebugHost: mocks.host,
    programDebugState: mocks.state,
    programDebugStart: mocks.start,
    programDebugBreakpoints: mocks.breakpoints,
    programDebugControlWait: mocks.controlWait,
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
const closedGrant = { enabled: false, allowAttach: false, allowEvaluate: false };

function conversation(id: string): Session {
  return { id, createdAt: "", updatedAt: "", status: "idle", goal: id };
}

function debugSession(id: string, sessionId: string, state: string): ProgramDebugSession {
  return {
    id, sessionId, adapterId: "lldb", state, owner: "human", epoch: 1, threadId: 1, stopEpoch: 1,
    stopReason: state === "stopped" ? "breakpoint" : undefined, startedAt: "2026-11-28T05:20:00Z", deadline: "", droppedOutput: 0,
  };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

function element(props: { chatActive?: string; checkout?: Checkout } = {}) {
  return (
    <DebugView
      workspace={ROOT}
      checkout={props.checkout ?? PROJECT_CHECKOUT}
      chatActive={props.chatActive ?? "s1"}
      sessions={[conversation("s1"), conversation("s2")]}
      visible
      links={{ onOpenConversation: vi.fn(), onOpenSettings: vi.fn(), onReopenProject: vi.fn(), onCreateConversation: vi.fn(async () => "new") }}
      labels={labels}
      onOpenFile={() => {}}
    />
  );
}

const emit = (event: RuntimeEvent) => act(() => { mocks.listeners.forEach((listener) => listener(event)); });

beforeEach(() => {
  localStorage.clear();
  mocks.listeners.clear();
  for (const mock of [mocks.host, mocks.state, mocks.start, mocks.breakpoints, mocks.controlWait, mocks.inspect, mocks.stop]) mock.mockReset();
  mocks.host.mockResolvedValue(configured);
  mocks.inspect.mockResolvedValue({ threads: [], truncated: false });
  mocks.breakpoints.mockResolvedValue({ path: "", breakpoints: [], exceptionFilters: [] });
});

describe("Run and Debug sessions", () => {
  // D42a-IR-F01. Core answers "disconnect" for a detach too (internal/debugger/control.go Disconnect):
  // the disconnect request carried terminateDebuggee=false and the program keeps running.
  it("reports a detach as a detach, not as a terminated program", async () => {
    const paused = debugSession("d1", "s1", "stopped");
    mocks.state.mockResolvedValue({ adapters: [], sessions: [paused], grant: openGrant } satisfies ProgramDebugState);
    mocks.stop.mockResolvedValue({ session: { ...paused, state: "closed" }, cleanup: "disconnect" });
    render(element());
    await userEvent.click(await screen.findByRole("button", { name: /^Stop/ }));
    await userEvent.click(await screen.findByRole("button", { name: labels.rdStopDetach }));
    expect(mocks.stop).toHaveBeenCalledWith({ sessionId: "s1", debugId: "d1", epoch: 1 }, false);
    expect(await screen.findByText(labels.rdCleanupDetached)).toBeInTheDocument();
    expect(screen.queryByText(labels.rdCleanupTerminated)).toBeNull();
  });

  // D42a-IR-F02. Core closes and unlists a session as soon as its adapter dies
  // (internal/debugger/manager.go events → stopSession; TestAdapterCrashPublishesLost): the view keeps
  // the row from the debug.session.lost event and says why, instead of dropping it without a word.
  it("keeps a session whose adapter died, says it disconnected and why, after Core stops listing it", async () => {
    mocks.state.mockResolvedValue({ adapters: [], sessions: [debugSession("d1", "s1", "running")], grant: openGrant } satisfies ProgramDebugState);
    render(element());
    expect(await screen.findByRole("status")).toHaveTextContent(labels.rdStateRunning);
    mocks.state.mockResolvedValue({ adapters: [], sessions: [], grant: openGrant } satisfies ProgramDebugState);
    const calls = mocks.state.mock.calls.length;
    emit({ type: "debug.session.lost", sessionId: "s1", seq: 1, at: "", data: { debugId: "d1", reason: "adapter exited unexpectedly" } });
    emit({ type: "debug.session.stopped", sessionId: "s1", seq: 2, at: "", data: { debugId: "d1", status: "closed" } });
    await waitFor(() => expect(mocks.state.mock.calls.length).toBeGreaterThan(calls));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(labels.rdStateLost));
    expect(screen.getByRole("status")).not.toHaveTextContent(labels.rdStateRunning);
    expect(screen.getByRole("alert")).toHaveTextContent(`${labels.rdLost} · adapter exited unexpectedly`);
    expect(screen.queryByRole("toolbar", { name: labels.rdControls })).toBeNull();
    // Core no longer counts it: it does not stand in for a live session.
    expect(screen.getByRole("button", { name: labels.rdStart })).toBeInTheDocument();
  });

  // D42a-IR-F03. A launch that was under way when the host changed must not select its session in the
  // new host's view (the new host's own session would vanish from it).
  it("does not let a launch answered after the host changed take over the new host's view", async () => {
    mocks.state.mockImplementation(async (id: string) => (id === "s1"
      ? { adapters: [], sessions: [], grant: openGrant }
      : { adapters: [], sessions: [debugSession("e1", "s2", "stopped")], grant: openGrant }) satisfies ProgramDebugState);
    const started = deferred<ProgramDebugSession>();
    mocks.start.mockReturnValue(started.promise);
    mocks.controlWait.mockResolvedValue({ session: debugSession("d9", "s1", "stopped"), stop: { reason: "breakpoint", stopEpoch: 1 } });
    const view = render(element());
    await userEvent.type(await screen.findByRole("textbox", { name: labels.rdProgram }), "build/app");
    await userEvent.click(screen.getByRole("button", { name: labels.rdStart }));
    view.rerender(element({ chatActive: "s2" }));
    expect(await screen.findByRole("status")).toHaveTextContent(`${labels.rdStateStopped} · ${labels.rdReasonBreakpoint}`);
    await act(async () => { started.resolve(debugSession("d9", "s1", "configuring")); });
    await waitFor(() => expect(mocks.controlWait).toHaveBeenCalled());
    await act(async () => { await Promise.resolve(); });
    expect(screen.getByRole("status")).toHaveTextContent(`${labels.rdStateStopped} · ${labels.rdReasonBreakpoint}`);
  });

  // D42a-IR-F03. The same for a stop's result: the old host's notice does not appear under the new one.
  it("does not show a stop answered after the host changed under the new host", async () => {
    mocks.state.mockImplementation(async (id: string) => ({ adapters: [], sessions: [debugSession(id === "s1" ? "d1" : "e1", id, "stopped")], grant: openGrant }) satisfies ProgramDebugState);
    const stopped = deferred<{ session: ProgramDebugSession; cleanup: string }>();
    mocks.stop.mockReturnValue(stopped.promise);
    const view = render(element());
    await userEvent.click(await screen.findByRole("button", { name: /^Stop/ }));
    await userEvent.click(await screen.findByRole("button", { name: labels.rdStopTerminate }));
    view.rerender(element({ chatActive: "s2" }));
    await waitFor(() => expect(mocks.state).toHaveBeenCalledWith("s2"));
    await act(async () => { stopped.resolve({ session: debugSession("d1", "s1", "closed"), cleanup: "disconnect" }); });
    await act(async () => { await Promise.resolve(); });
    expect(screen.queryByText(labels.rdCleanupTerminated)).toBeNull();
  });

  // D42a-IR-F04. Right after a host switch the sessions on screen are still the old host's; the saved
  // breakpoints of the new checkout must not be sent to them under the new host.
  it("never sends the new checkout's breakpoints to the previous host's sessions", async () => {
    toggleBreakpoint("/wt/b", "b.c", 7);
    mocks.state.mockImplementation(async (id: string) => (id === "s1"
      ? { adapters: [], sessions: mocks.start.mock.calls.length ? [debugSession("d1", "s1", "running")] : [], grant: openGrant }
      : { adapters: [], sessions: [], grant: openGrant }) satisfies ProgramDebugState);
    mocks.start.mockResolvedValue(debugSession("d1", "s1", "configuring"));
    mocks.controlWait.mockResolvedValue({ session: debugSession("d1", "s1", "running"), stop: { reason: "timeout" } });
    const view = render(element());
    await userEvent.type(await screen.findByRole("textbox", { name: labels.rdProgram }), "build/app");
    await userEvent.click(screen.getByRole("button", { name: labels.rdStart }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(labels.rdStateRunning));
    view.rerender(element({ checkout: { key: "/wt/b", session: "s2", branch: "b" } }));
    await waitFor(() => expect(mocks.state).toHaveBeenCalledWith("s2"));
    await act(async () => { await Promise.resolve(); });
    expect(mocks.breakpoints.mock.calls.filter(([target]) => target.debugId === "d1" && target.sessionId === "s2")).toEqual([]);
  });

  // D42a-IR-F05. Opening the project again replaces Core's engine: its grants (in memory, per engine)
  // and debug sessions are gone, so the view reads the host again instead of keeping the old answer.
  it("reads the host's grant and sessions again after the project is opened again", async () => {
    mocks.state.mockResolvedValue({ adapters: [], sessions: [debugSession("d1", "s1", "stopped")], grant: openGrant } satisfies ProgramDebugState);
    render(element());
    expect(await screen.findByRole("status")).toHaveTextContent(labels.rdStateStopped);
    mocks.state.mockResolvedValue({ adapters: [], sessions: [], grant: closedGrant } satisfies ProgramDebugState);
    act(() => noteProjectOpened());
    expect(await screen.findByRole("button", { name: labels.rdGrantAllow })).toBeInTheDocument();
    expect(screen.queryByRole("status")).toBeNull();
  });
});

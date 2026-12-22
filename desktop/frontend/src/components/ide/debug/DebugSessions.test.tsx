/*
 * Run and Debug's debug sessions over their lifetime (module-4-debug DESIGN §3.2, §3.7, §3.8):
 * what a stop reports, a session Core drops after its adapter died, a host switch while an action
 * is in flight, and the project opened again. Independent review D4-2a (D42a-IR-F01–F05).
 */
import { act, render, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { noteProjectOpened } from "../../../lib/debug-discovery";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugHost, ProgramDebugSession, ProgramDebugState } from "../../../lib/program-debug-types";
import { toggleBreakpoint } from "../../../lib/program-breakpoints";
import type { RuntimeEvent, Session } from "../../../types";
import { DebugHarness } from "../../../test/debug-harness";
import type { Checkout } from "../../../workbench/store/types";
import { useProgramDebug } from "./useProgramDebug";

const mocks = vi.hoisted(() => ({
  host: vi.fn(),
  state: vi.fn(),
  start: vi.fn(),
  breakpoints: vi.fn(),
  controlWait: vi.fn(),
  inspect: vi.fn(),
  stop: vi.fn(),
  grant: vi.fn(),
  takeover: vi.fn(),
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
    programDebugGrant: mocks.grant,
    programDebugTakeover: mocks.takeover,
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
  return { id, createdAt: "", updatedAt: "", status: "idle", goal: id, runtime: { kind: "local" } };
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
  return <DebugHarness workspace={ROOT} checkout={props.checkout} chatActive={props.chatActive} sessions={[conversation("s1"), conversation("s2")]} />;
}

const emit = (event: RuntimeEvent) => act(() => { mocks.listeners.forEach((listener) => listener(event)); });

beforeEach(() => {
  localStorage.clear();
  mocks.listeners.clear();
  for (const mock of [mocks.host, mocks.state, mocks.start, mocks.breakpoints, mocks.controlWait, mocks.inspect, mocks.stop, mocks.grant, mocks.takeover]) mock.mockReset();
  mocks.host.mockResolvedValue(configured);
  mocks.inspect.mockResolvedValue({ threads: [], truncated: false });
  mocks.breakpoints.mockResolvedValue({ path: "", breakpoints: [], exceptionFilters: [] });
});

describe("Run and Debug sessions", () => {
  it("shows an accepted daemon command whose wait timed out without resending it", async () => {
    const target = { serverInstanceId: "daemon-one", debugId: "d1", controlEpoch: "9007199254740993" };
    const paused = { ...debugSession("d1", "s1", "stopped"), target, hostStopEpoch: "9007199254740995" };
    const running = { ...paused, state: "running" };
    mocks.host.mockResolvedValue({ ...configured, revision: "" });
    mocks.state.mockImplementation(async () => ({ adapters: [], grant: openGrant, sessions: [mocks.controlWait.mock.calls.length ? running : paused] }));
    mocks.controlWait.mockResolvedValue({ session: running, accepted: true, waitOutcome: "timeout", stop: { reason: "timeout" } });
    render(element());
    await userEvent.click(await screen.findByRole("button", { name: /^Continue/ }));
    expect(await screen.findByText(labels.rdWaitTimedOut)).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: labels.rdPause })).toBeEnabled();
    expect(mocks.controlWait).toHaveBeenCalledTimes(1);
    expect(mocks.controlWait).toHaveBeenCalledWith(expect.objectContaining({ target, hostStopEpoch: paused.hostStopEpoch, action: "continue" }), 2, false, false);
  });
  // D42a-IR-F01. Core answers "disconnect" for a detach too (internal/debugger/control.go Disconnect):
  // the disconnect request carried terminateDebuggee=false.
  it("reports a detach as a detach, not as a terminated program", async () => {
    const paused = debugSession("d1", "s1", "stopped");
    mocks.state.mockResolvedValue({ adapters: [], sessions: [paused], grant: openGrant } satisfies ProgramDebugState);
    mocks.stop.mockResolvedValue({ session: { ...paused, state: "closed" }, cleanup: "disconnect" });
    render(element());
    await userEvent.click(await screen.findByRole("button", { name: /^Stop/ }));
    await userEvent.click(await screen.findByRole("button", { name: labels.rdStopDetach }));
    expect(mocks.stop).toHaveBeenCalledWith({ sessionId: "s1", debugId: "d1", epoch: 1 }, false);
    // lldb: the notice also says the program it started may have ended (M4-L13; the packaged D4-2 run
    // saw it end, DEBUG-DETACH-001), never that it keeps running.
    expect(await screen.findByText(labels.rdCleanupDetachedLldb)).toBeInTheDocument();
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

  // M4-L14, found by the packaged D4-2 run over the real lldb-dap: launched with no breakpoint, the
  // program runs, but lldb-dap sends no `continued` after configurationDone and Core keeps the session
  // "configuring" until a stop. A session whose configure Core carried out is running; one the window
  // did not configure (an Agent's) keeps Core's word.
  it("shows a launched session running once Core carried out its configure", async () => {
    mocks.state.mockImplementation(async () => ({
      adapters: [], grant: openGrant,
      sessions: mocks.start.mock.calls.length ? [debugSession("d1", "s1", "configuring"), { ...debugSession("d2", "s1", "configuring"), owner: "agent", startedAt: "2026-11-28T05:10:00Z" }] : [],
    }) satisfies ProgramDebugState);
    mocks.start.mockResolvedValue(debugSession("d1", "s1", "configuring"));
    mocks.controlWait.mockResolvedValue({ session: debugSession("d1", "s1", "configuring"), stop: { reason: "timeout" } });
    render(element());
    await userEvent.type(await screen.findByRole("textbox", { name: labels.rdProgram }), "build/app");
    await userEvent.click(screen.getByRole("button", { name: labels.rdStart }));
    expect(mocks.controlWait).toHaveBeenCalledWith(expect.objectContaining({ debugId: "d1", action: "configure" }), expect.anything(), false, false);
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent(labels.rdStateRunning));
    const rows = screen.getAllByRole("option").map((row) => row.textContent);
    expect(rows).toEqual([`build/app${labels.rdStateRunning}`, `lldb${labels.rdStateConfiguring}`]);
  });

  // M4-L12, found by the packaged D4-2 run over the real lldb-dap. Core fixes what a debug session may
  // do when it starts (runtime/dap_debugger.go startProgramDebug). Turning "evaluation with side
  // effects" on reaches only sessions started afterwards, including one the Agent started since the
  // window's last read; those may run code, the earlier ones not.
  it("lets only sessions started after the grant run code", async () => {
    const evaluate = { ...openGrant, allowEvaluate: true };
    const listing = (sessions: ProgramDebugSession[], grant = openGrant) => ({ adapters: [], sessions, grant }) satisfies ProgramDebugState;
    mocks.state.mockResolvedValue(listing([debugSession("d1", "s1", "stopped")]));
    const { result } = renderHook(() => useProgramDebug({ host: "s1", opened: 0, root: ROOT, labels }));
    await waitFor(() => expect(result.current.sessions).toHaveLength(1));
    // The Agent started d2 meanwhile; Core lists it on the read just before the grant changes.
    mocks.state.mockResolvedValueOnce(listing([debugSession("d1", "s1", "stopped"), debugSession("d2", "s1", "running")]));
    mocks.state.mockResolvedValue(listing([debugSession("d1", "s1", "stopped"), debugSession("d2", "s1", "running"), debugSession("d3", "s1", "stopped")], evaluate));
    mocks.grant.mockResolvedValue(undefined);
    await act(() => result.current.grant(evaluate));
    expect(mocks.grant).toHaveBeenCalledWith("s1", evaluate);
    await waitFor(() => expect(result.current.sessions).toHaveLength(3));
    const runs = (id: string) => result.current.runsCode(result.current.sessions.find((session) => session.id === id)!);
    expect([runs("d1"), runs("d2"), runs("d3")]).toEqual([false, false, true]);
    // A refusal Core gave for d3 anyway turns it off too.
    act(() => result.current.startedBeforeEvaluate("d3"));
    expect(runs("d3")).toBe(false);
  });

  // D42P-IR-F01. What the window learnt about a host's sessions — started before the grant to run code
  // (M4-L12), configured by this window (M4-L14) — is about Core's sessions, not about the host in
  // front: the Agent panel going to another conversation and back must not forget it. Core still
  // refuses code in d1 and still says "configuring" for d2.
  it("keeps what it learnt of a host's sessions across a host change and back", async () => {
    const evaluate = { ...openGrant, allowEvaluate: true };
    let grant = openGrant;
    const s1 = () => [debugSession("d1", "s1", "stopped"), ...(mocks.start.mock.calls.length ? [{ ...debugSession("d2", "s1", "configuring"), startedAt: "2026-11-28T05:30:00Z" }] : [])];
    mocks.state.mockImplementation(async (host: string) => ({ adapters: [], sessions: host === "s1" ? s1() : [], grant: host === "s1" ? grant : openGrant }) satisfies ProgramDebugState);
    mocks.grant.mockImplementation(async (_host: string, next: typeof openGrant) => { grant = next; });
    mocks.start.mockResolvedValue(debugSession("d2", "s1", "configuring"));
    mocks.controlWait.mockResolvedValue({ session: debugSession("d2", "s1", "configuring"), stop: { reason: "timeout" } });
    const { result, rerender } = renderHook((props: { host: string }) => useProgramDebug({ host: props.host, opened: 0, root: ROOT, labels }), { initialProps: { host: "s1" } });
    await waitFor(() => expect(result.current.sessions).toHaveLength(1));
    await act(() => result.current.grant(evaluate));
    await act(() => result.current.launch({ adapterId: "lldb", program: "build/app", args: [] }));
    await waitFor(() => expect(result.current.sessions).toHaveLength(2));
    const seen = () => {
      const [d1, d2] = result.current.sessions;
      return { d1: result.current.runsCode(d1), d2: d2.state };
    };
    expect(seen()).toEqual({ d1: false, d2: "running" });
    rerender({ host: "s2" });
    await waitFor(() => expect(result.current.state).toBeDefined());
    expect(result.current.sessions).toHaveLength(0);
    rerender({ host: "s1" });
    await waitFor(() => expect(result.current.sessions).toHaveLength(2));
    expect(seen()).toEqual({ d1: false, d2: "running" });
  });

  // M4-L16. Core lets an Agent control only the debug sessions its own run started
  // (runtime/dap_tools.go runDebugger.control: "debug session belongs to another run"). A session you
  // launched has no run, so handing it to the Agent would leave it with nobody able to step it until
  // you took it over again: it offers no hand-back. An Agent's session you took over does.
  it("offers Hand Back to Agent only on a session the Agent's run started", async () => {
    const yours = debugSession("d1", "s1", "stopped");
    const taken = { ...debugSession("d2", "s1", "stopped"), runId: "r1", epoch: 2 };
    mocks.state.mockResolvedValue({ adapters: [], sessions: [yours], grant: openGrant } satisfies ProgramDebugState);
    const { unmount } = render(element());
    await screen.findByRole("toolbar", { name: labels.rdControls });
    expect(screen.queryByRole("button", { name: labels.rdHandBack })).toBeNull();
    unmount();
    mocks.state.mockResolvedValue({ adapters: [], sessions: [taken], grant: openGrant } satisfies ProgramDebugState);
    mocks.takeover.mockResolvedValue({ ...taken, owner: "agent", epoch: 3 });
    render(element());
    await userEvent.click(await screen.findByRole("button", { name: labels.rdHandBack }));
    expect(mocks.takeover).toHaveBeenCalledWith({ sessionId: "s1", debugId: "d2", epoch: 2 }, "agent");
  });
});

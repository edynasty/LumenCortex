/*
 * The Debug Console against Core's evaluation contract (module-4-debug DESIGN §3.12,
 * internal/debugger/manager.go Evaluate at b21049c): without "Run code" only a variable name is looked
 * up and anything else is Core's refusal, said as the read-only rule; "Run code" needs the grant; a
 * stale frame is read again. The record is Core's debug events, bounded per session and per window.
 */
import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugSession } from "../../../lib/program-debug-types";
import type { RuntimeEvent } from "../../../types";
import { appendLine, CONSOLE_LINES, CONSOLE_SESSIONS, eventEntry, useDebugConsole, type ConsoleLine, type ConsoleLogs } from "./useDebugConsole";
import { useDebugInspection, type DebugInspection } from "./useDebugInspection";

const mocks = vi.hoisted(() => ({ evaluate: vi.fn(), inspect: vi.fn(), state: vi.fn(), startedBefore: vi.fn(), listeners: [] as ((event: RuntimeEvent) => void)[] }));

vi.mock("../../../lib/bridge", () => ({
  bridge: { programDebugEvaluate: mocks.evaluate, programDebugInspect: mocks.inspect, programDebugState: mocks.state },
  onRuntimeEvent: (callback: (event: RuntimeEvent) => void) => {
    mocks.listeners.push(callback);
    return () => { mocks.listeners = mocks.listeners.filter((item) => item !== callback); };
  },
}));

const labels = copy.en;
const paused: ProgramDebugSession = {
  id: "d1", sessionId: "s1", adapterId: "lldb", state: "stopped", owner: "human", epoch: 4, threadId: 1, stopEpoch: 2,
  stopReason: "breakpoint", startedAt: "", deadline: "", droppedOutput: 0,
};

function inspection(overrides: Partial<DebugInspection["view"]> = {}) {
  return {
    view: { threads: [], frames: {}, moreFrames: {}, threadId: 1, frameId: 9, scopes: [], variables: {}, expanded: [], frozen: false, reread: false, unsettled: false, error: "", stop: 2, stoppedThread: 1, ...overrides },
    readable: true,
    openFrame: vi.fn(),
    openThread: vi.fn(),
    toggleVariable: vi.fn(),
    moreVariables: vi.fn(),
    reload: vi.fn(),
  } satisfies DebugInspection;
}

// `null`: no debug session selected.
function setup(session: ProgramDebugSession | null = paused, codeGranted = false, view = inspection()) {
  const hook = renderHook((props: { session: ProgramDebugSession | undefined; codeGranted: boolean }) =>
    useDebugConsole({ host: "s1", session: props.session, inspection: view, codeGranted: props.codeGranted, onStartedBefore: mocks.startedBefore, labels }), { initialProps: { session: session ?? undefined, codeGranted } });
  return { ...hook, view };
}

function emit(type: string, data: Record<string, unknown>) {
  act(() => mocks.listeners.forEach((listener) => listener({ seq: 1, at: "2026-11-28T08:00:01Z", type, sessionId: "s9", data })));
}

const kinds = (lines: readonly ConsoleLine[]) => lines.map((line) => (line.kind === "refused" ? `refused:${line.why}` : line.kind));

beforeEach(() => {
  mocks.evaluate.mockReset();
  mocks.inspect.mockReset();
  mocks.state.mockReset();
  mocks.startedBefore.mockReset();
  mocks.listeners = [];
});

describe("the Debug Console record", () => {
  it("records Core's session events, under the debug session, whichever conversation hosts it", () => {
    const { result } = setup();
    emit("debug.stopped", { debugId: "d1", reason: "breakpoint", threadId: 1 });
    emit("debug.output", { debugId: "d1" });
    emit("debug.continued", { debugId: "d1" });
    emit("debug.exited", { debugId: "d1", exitCode: 3 });
    emit("debug.stopped", { debugId: "d2", reason: "step", threadId: 1 });
    expect(result.current.lines.map((line) => line.kind === "event" && line.event)).toEqual(["stopped", "continued", "exited"]);
    const exited = result.current.lines[2];
    expect(exited.kind === "event" && exited.exitCode).toBe(3);
    expect(result.current.lines[0].at).toBe("2026-11-28T08:00:01Z");
  });

  it("keeps the newest 500 lines of a session and the 16 most recent sessions", () => {
    let logs: ConsoleLogs = { order: [], lines: {} };
    const line = (id: number): ConsoleLine => ({ kind: "value", text: String(id), id, at: "" });
    for (let id = 1; id <= CONSOLE_LINES + 5; id++) logs = appendLine(logs, "a", line(id));
    expect(logs.lines.a).toHaveLength(CONSOLE_LINES);
    expect(logs.lines.a[0]).toMatchObject({ text: "6" });
    for (let session = 0; session < CONSOLE_SESSIONS; session++) logs = appendLine(logs, `s${session}`, line(0));
    expect(logs.lines.a).toBeUndefined();
    // A session written to again is the most recent, not the next one out.
    logs = appendLine(logs, "s0", line(0));
    logs = appendLine(logs, "new", line(0));
    expect(logs.lines.s0).toBeDefined();
    expect(logs.lines.s1).toBeUndefined();
  });

  it("maps only the events it records", () => {
    expect(eventEntry("debug.session.stopped", { cleanupFailed: true })).toEqual({ kind: "event", event: "closed", cleanupFailed: true });
    expect(eventEntry("debug.session.lost", { reason: "adapter exited unexpectedly" })).toEqual({ kind: "event", event: "lost", reason: "adapter exited unexpectedly" });
    expect(eventEntry("debug.thread", {})).toBeNull();
    expect(eventEntry("debug.agent.state", {})).toBeNull();
  });
});

describe("evaluating in the Debug Console", () => {
  it("looks a name up without running code and says Core's read-only rule for anything else", async () => {
    const { result } = setup();
    mocks.evaluate.mockResolvedValueOnce({ expression: "count", value: "42" });
    await act(() => result.current.evaluate(" count "));
    expect(mocks.evaluate).toHaveBeenLastCalledWith({ sessionId: "s1", debugId: "d1", epoch: 4 }, 9, "count", false);

    mocks.evaluate.mockRejectedValueOnce(new Error("debug operation denied"));
    await act(() => result.current.evaluate("count + 1"));
    mocks.evaluate.mockRejectedValueOnce(new Error("variable \"missing\" not in bounded visible scopes"));
    await act(() => result.current.evaluate("missing"));
    // A name refused is a control refusal, not the read-only rule: Core's words, not a wrong hint.
    mocks.evaluate.mockRejectedValueOnce(new Error("debug operation denied"));
    await act(() => result.current.evaluate("total"));

    expect(kinds(result.current.lines)).toEqual(["input", "value", "input", "refused:readOnly", "input", "refused:notFound", "input", "error"]);
    expect(result.current.lines[1]).toMatchObject({ text: "42" });
    expect(result.current.lines[7]).toMatchObject({ text: labels.rdErrorDenied });
    expect(result.current.history).toEqual(["count", "count + 1", "missing", "total"]);
  });

  it("runs code only with the grant, and reads the frame again after it ran", async () => {
    const { result, rerender, view } = setup();
    act(() => result.current.setCode(true));
    expect(result.current.code).toBe(false);

    rerender({ session: paused, codeGranted: true });
    expect(result.current.code).toBe(true);
    mocks.evaluate.mockResolvedValueOnce({ expression: "n = 3", value: "3" });
    await act(() => result.current.evaluate("n = 3"));
    expect(mocks.evaluate).toHaveBeenLastCalledWith(expect.anything(), 9, "n = 3", true);
    expect(view.openFrame).toHaveBeenCalledWith(1, 9);
    expect(result.current.lines[0]).toMatchObject({ kind: "input", code: true });

    // Core's own answer when the grant went away meanwhile: Core's grant, read again, is off.
    mocks.evaluate.mockResolvedValueOnce({ expression: "n", value: "", notGranted: true });
    mocks.state.mockResolvedValueOnce({ adapters: [], sessions: [paused], grant: { enabled: true, allowAttach: false, allowEvaluate: false } });
    await act(() => result.current.evaluate("n"));
    expect(kinds(result.current.lines).at(-1)).toBe("refused:notGranted");
    expect(mocks.startedBefore).not.toHaveBeenCalled();
  });

  // M4-L12, found by the packaged D4-2 run over the real lldb-dap: Core fixes a debug session's
  // permission to evaluate with side effects when it starts. Allowing it later and running code in a
  // session started before is refused while the conversation's grant reads on; that is said as such
  // (stop and start again), not as a missing grant, and the window is told so "Run code" turns off.
  it("says a session started before the grant keeps its old permissions", async () => {
    const { result } = setup(paused, true);
    act(() => result.current.setCode(true));
    mocks.evaluate.mockResolvedValueOnce({ expression: "n * 2", value: "", notGranted: true });
    mocks.state.mockResolvedValueOnce({ adapters: [], sessions: [paused], grant: { enabled: true, allowAttach: false, allowEvaluate: true } });
    await act(() => result.current.evaluate("n * 2"));
    expect(kinds(result.current.lines)).toEqual(["input", "refused:startedBefore"]);
    expect(mocks.startedBefore).toHaveBeenCalledWith("d1");
    // Core's grant unreadable: said as the missing grant, nothing reported.
    mocks.evaluate.mockResolvedValueOnce({ expression: "n * 2", value: "", notGranted: true });
    mocks.state.mockRejectedValueOnce(new Error("runtime closed"));
    await act(() => result.current.evaluate("n * 2"));
    expect(kinds(result.current.lines).at(-1)).toBe("refused:notGranted");
    expect(mocks.startedBefore).toHaveBeenCalledTimes(1);
  });

  it("a stale frame is read again and said so", async () => {
    const { result, view } = setup();
    mocks.evaluate.mockResolvedValueOnce({ expression: "count", value: "", stale: true });
    await act(() => result.current.evaluate("count"));
    expect(kinds(result.current.lines)).toEqual(["input", "refused:stale"]);
    expect(view.reload).toHaveBeenCalledTimes(1);
  });

  it("says why nothing can be evaluated, and sends nothing then", async () => {
    expect(setup(null).result.current.blocked).toBe(labels.dcNoSession);
    expect(setup({ ...paused, owner: "agent" }).result.current.blocked).toBe(labels.dcAgent);
    expect(setup({ ...paused, state: "running" }).result.current.blocked).toBe(labels.dcRunning);
    expect(setup({ ...paused, state: "terminated" }).result.current.blocked).toBe(labels.dcEnded);
    const reading = setup(paused, false, inspection({ frameId: undefined }));
    expect(reading.result.current.blocked).toBe(labels.dcReading);
    // The content is from an earlier stop: its frame id is no longer Core's.
    expect(setup(paused, false, inspection({ stop: 1 })).result.current.blocked).toBe(labels.dcReading);
    await act(() => reading.result.current.evaluate("count"));
    expect(mocks.evaluate).not.toHaveBeenCalled();
  });

  // D42c-IR-F01: the answer can land after the person selected another session or frame (a side-effect
  // evaluation waits on the adapter up to Core's 15 s). Re-reading must follow what is shown now, never
  // put the asked frame's id into another session's view or pull the call stack back to it.
  describe("an answer that lands after the selection moved", () => {
    const other: ProgramDebugSession = { ...paused, id: "d2", epoch: 7, stopEpoch: 5 };
    // Each session's adapter has its own frames: d1 has 9 and 10, d2 has 50.
    const framesOf: Record<string, number[]> = { d1: [9, 10], d2: [50] };
    const frame = (id: number) => ({ id, name: `f${id}`, line: id, source: { path: "main.go", outsideCheckout: false } });
    function live() {
      mocks.inspect.mockImplementation(async (control: { debugId: string }, kind: string, reference: number) => {
        if (kind === "threads") return { threads: [{ id: 1, name: "main" }], truncated: false };
        if (kind === "stackTrace") return { stackFrames: framesOf[control.debugId].map(frame), truncated: false };
        if (kind === "scopes") return { scopes: [{ name: "Locals", variablesReference: reference * 10 }], truncated: false };
        return { variables: [], truncated: false };
      });
      return renderHook(({ session }: { session: ProgramDebugSession }) => {
        const inspection = useDebugInspection("s1", session);
        return { inspection, console: useDebugConsole({ host: "s1", session, inspection, codeGranted: true, onStartedBefore: mocks.startedBefore, labels }) };
      }, { initialProps: { session: paused } });
    }
    function pendingAnswer() {
      let answer: (value: unknown) => void = () => undefined;
      mocks.evaluate.mockReturnValueOnce(new Promise((resolve) => { answer = resolve; }));
      return (value: unknown) => answer(value);
    }

    it("re-reads nothing in another session after code ran in the one asked", async () => {
      const { result, rerender } = live();
      await waitFor(() => expect(result.current.inspection.view.frameId).toBe(9));
      act(() => result.current.console.setCode(true));
      const answer = pendingAnswer();
      let evaluation: Promise<void> = Promise.resolve();
      act(() => { evaluation = result.current.console.evaluate("n = 3"); });
      rerender({ session: other });
      await waitFor(() => expect(result.current.inspection.view.frameId).toBe(50));
      mocks.inspect.mockClear();
      await act(async () => {
        answer({ expression: "n = 3", value: "3" });
        await evaluation;
      });
      expect(mocks.inspect).not.toHaveBeenCalled();
      expect(result.current.inspection.view.frameId).toBe(50);
    });

    it("keeps the frame selected meanwhile and re-reads that one", async () => {
      const { result } = live();
      await waitFor(() => expect(result.current.inspection.view.frameId).toBe(9));
      act(() => result.current.console.setCode(true));
      const answer = pendingAnswer();
      let evaluation: Promise<void> = Promise.resolve();
      act(() => { evaluation = result.current.console.evaluate("n = 3"); });
      act(() => result.current.inspection.openFrame(1, 10));
      await waitFor(() => expect(result.current.inspection.view.frameId).toBe(10));
      mocks.inspect.mockClear();
      await act(async () => {
        answer({ expression: "n = 3", value: "3" });
        await evaluation;
      });
      await waitFor(() => expect(mocks.inspect).toHaveBeenCalledWith(expect.objectContaining({ debugId: "d1" }), "scopes", 10));
      expect(mocks.inspect).not.toHaveBeenCalledWith(expect.anything(), "scopes", 9);
      expect(result.current.inspection.view.frameId).toBe(10);
    });

    it("a stale answer for a session no longer shown does not re-read the one shown", async () => {
      const { result, rerender } = live();
      await waitFor(() => expect(result.current.inspection.view.frameId).toBe(9));
      const answer = pendingAnswer();
      let evaluation: Promise<void> = Promise.resolve();
      act(() => { evaluation = result.current.console.evaluate("count"); });
      rerender({ session: other });
      await waitFor(() => expect(result.current.inspection.view.frameId).toBe(50));
      mocks.inspect.mockClear();
      await act(async () => {
        answer({ expression: "count", value: "", stale: true });
        await evaluation;
      });
      expect(mocks.inspect).not.toHaveBeenCalled();
      expect(result.current.inspection.view.frozen).toBe(false);
    });
  });
});


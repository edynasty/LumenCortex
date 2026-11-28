/*
 * The Debug Console against Core's evaluation contract (module-4-debug DESIGN §3.12,
 * internal/debugger/manager.go Evaluate at b21049c): without "Run code" only a variable name is looked
 * up and anything else is Core's refusal, said as the read-only rule; "Run code" needs the grant; a
 * stale frame is read again. The record is Core's debug events, bounded per session and per window.
 */
import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugSession } from "../../../lib/program-debug-types";
import type { RuntimeEvent } from "../../../types";
import { appendLine, CONSOLE_LINES, CONSOLE_SESSIONS, eventEntry, useDebugConsole, type ConsoleLine, type ConsoleLogs } from "./useDebugConsole";
import type { DebugInspection } from "./useDebugInspection";

const mocks = vi.hoisted(() => ({ evaluate: vi.fn(), listeners: [] as ((event: RuntimeEvent) => void)[] }));

vi.mock("../../../lib/bridge", () => ({
  bridge: { programDebugEvaluate: mocks.evaluate },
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
    useDebugConsole({ host: "s1", session: props.session, inspection: view, codeGranted: props.codeGranted, labels }), { initialProps: { session: session ?? undefined, codeGranted } });
  return { ...hook, view };
}

function emit(type: string, data: Record<string, unknown>) {
  act(() => mocks.listeners.forEach((listener) => listener({ seq: 1, at: "2026-11-28T08:00:01Z", type, sessionId: "s9", data })));
}

const kinds = (lines: readonly ConsoleLine[]) => lines.map((line) => (line.kind === "refused" ? `refused:${line.why}` : line.kind));

beforeEach(() => {
  mocks.evaluate.mockReset();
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

    // Core's own answer when the grant went away meanwhile.
    mocks.evaluate.mockResolvedValueOnce({ expression: "n", value: "", notGranted: true });
    await act(() => result.current.evaluate("n"));
    expect(kinds(result.current.lines).at(-1)).toBe("refused:notGranted");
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
});

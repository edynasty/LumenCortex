/*
 * The Debug Console's input (module-4-debug DESIGN §3.12): Enter evaluates once, an input method's
 * Enter only confirms its candidate, ↑ / ↓ walk the session's earlier expressions and give back the
 * draft, and a console that cannot evaluate says why. "Run code" says it needs the grant.
 */
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugOutputBatch, ProgramDebugSession } from "../../../lib/program-debug-types";
import { DebugConsole } from "./DebugConsole";
import type { DebugConsole as ConsoleState } from "./useDebugConsole";
import type { IdeDebug } from "./useIdeDebug";

const daemon = vi.hoisted(() => ({ output: vi.fn(), evaluate: vi.fn(), control: vi.fn(), stop: vi.fn() }));
vi.mock("../../../lib/bridge", () => ({
  bridge: {
    readProgramDebugOutput: daemon.output,
    programDebugEvaluate: daemon.evaluate,
    programDebugControlWait: daemon.control,
    programDebugStop: daemon.stop,
  },
}));

const labels = copy.en;
const paused: ProgramDebugSession = {
  id: "d1", sessionId: "s1", adapterId: "lldb", state: "stopped", owner: "human", epoch: 4, threadId: 1, stopEpoch: 2,
  stopReason: "breakpoint", startedAt: "", deadline: "", droppedOutput: 0,
};

// `before`: sessions that started before the grant to evaluate with side effects (M4-L12).
function debugWith(console: Partial<ConsoleState>, allowEvaluate = false, before: string[] = []) {
  const state: ConsoleState = {
    lines: [], blocked: "", evaluating: false, code: false, setCode: vi.fn(), history: [], clear: vi.fn(), evaluate: vi.fn(async () => undefined),
    ...console,
  };
  const debug = {
    config: { environment: false, discover: true, source: "setting", adapters: [] },
    configError: "",
    program: {
      selected: paused, sessions: [paused], programs: { d1: "./demo" }, select: vi.fn(),
      state: { adapters: [], sessions: [paused], grant: { enabled: true, allowAttach: false, allowEvaluate } },
      runsCode: (session: ProgramDebugSession) => allowEvaluate && !before.includes(session.id),
    },
    console: state,
  };
  return { debug: debug as unknown as IdeDebug, state };
}

function show(debug: IdeDebug) {
  return render(<DebugConsole debug={debug} title={<span>tabs</span>} visible focusRequest={0} onClose={vi.fn()} labels={labels} />);
}

describe("the Debug Console", () => {
  it("shows a daemon gap and retained output, then closes without sending any debugger command", async () => {
    const target = { serverInstanceId: "daemon", debugId: "d1", controlEpoch: "9007199254740993" };
    const session = { ...paused, target, hostStopEpoch: "9007199254740995" };
    const { debug, state } = debugWith({});
    const daemonDebug: IdeDebug = {
      ...debug,
      config: { environment: false, discover: true, source: "setting", adapters: [], revision: "" },
      program: { ...debug.program, selected: session, sessions: [session] },
    };
    const { promise: pending, resolve: finish } = Promise.withResolvers<ProgramDebugOutputBatch>();
    daemon.output.mockReset().mockResolvedValueOnce({ items: [
      { kind: "gap", target, offset: "0", nextOffset: "20", omissionVisible: true },
      { kind: "data", target, offset: "20", nextOffset: "27", dataBase64: "cmV0YWluCg==", omissionVisible: false },
    ] }).mockReturnValueOnce(pending);
    const panel = (visible: boolean) => <DebugConsole debug={daemonDebug} title={null} visible={visible} focusRequest={0} onClose={() => view.rerender(panel(false))} labels={labels} />;
    const view = render(panel(true));
    const log = screen.getByRole("log", { name: labels.dcLog });
    await waitFor(() => expect(log).toHaveTextContent(labels.dcOutputGap));
    expect(log).toHaveTextContent("retain");
    expect(log).not.toHaveTextContent(labels.dcOutputNote);
    expect(daemon.output).toHaveBeenNthCalledWith(1, expect.objectContaining({ target }), "0");
    expect(daemon.output).toHaveBeenNthCalledWith(2, expect.objectContaining({ target }), "27");
    fireEvent.click(screen.getByRole("button", { name: `${labels.closePanel} ⌘J` }));
    await act(async () => { finish({ items: null }); });
    expect(daemon.output).toHaveBeenCalledTimes(2);
    expect(state.evaluate).not.toHaveBeenCalled();
    expect(daemon.evaluate).not.toHaveBeenCalled();
    expect(daemon.control).not.toHaveBeenCalled();
    expect(daemon.stop).not.toHaveBeenCalled();
  });
  it("evaluates on Enter, not on an input method's Enter", async () => {
    const { debug, state } = debugWith({});
    show(debug);
    const field = screen.getByRole("textbox", { name: labels.dcInput });
    await userEvent.type(field, "count");
    fireEvent.keyDown(field, { key: "Enter", keyCode: 229 });
    expect(state.evaluate).not.toHaveBeenCalled();
    fireEvent.keyDown(field, { key: "Enter" });
    expect(state.evaluate).toHaveBeenCalledWith("count");
    expect(field).toHaveValue("");
  });

  it("walks the earlier expressions with ↑ / ↓ and gives the draft back", async () => {
    const { debug } = debugWith({ history: ["a", "b"] });
    show(debug);
    const field = screen.getByRole("textbox", { name: labels.dcInput });
    await userEvent.type(field, "dra");
    fireEvent.keyDown(field, { key: "ArrowUp" });
    expect(field).toHaveValue("b");
    fireEvent.keyDown(field, { key: "ArrowUp" });
    fireEvent.keyDown(field, { key: "ArrowUp" });
    expect(field).toHaveValue("a");
    fireEvent.keyDown(field, { key: "ArrowDown" });
    expect(field).toHaveValue("b");
    fireEvent.keyDown(field, { key: "ArrowDown" });
    expect(field).toHaveValue("dra");
  });

  it("says why it cannot evaluate and takes no input then", () => {
    const { debug } = debugWith({ blocked: labels.dcRunning });
    show(debug);
    const field = screen.getByRole("textbox", { name: labels.dcInput });
    expect(field).toBeDisabled();
    expect(field).toHaveAccessibleDescription(labels.dcRunning);
  });

  it("\"Run code\" needs the conversation's grant, and says so", () => {
    show(debugWith({}).debug);
    const toggle = screen.getByRole("checkbox", { name: new RegExp(labels.dcRunCode) });
    expect(toggle).toBeDisabled();
    expect(toggle).toHaveAccessibleDescription(labels.dcNeedsGrant);
  });

  it("\"Run code\" says a session started before the grant needs a restart (M4-L12)", () => {
    const { unmount } = show(debugWith({}, true, ["d1"]).debug);
    const toggle = screen.getByRole("checkbox", { name: new RegExp(labels.dcRunCode) });
    expect(toggle).toBeDisabled();
    expect(toggle).toHaveAccessibleDescription(labels.dcNeedsRestart);
    unmount();
    show(debugWith({}, true).debug);
    expect(screen.getByRole("checkbox", { name: new RegExp(labels.dcRunCode) })).toBeEnabled();
  });

  it("states that the program's output is not here, rather than showing an empty record", () => {
    show(debugWith({}).debug);
    expect(screen.getByRole("log", { name: labels.dcLog })).toHaveTextContent(labels.dcOutputNote);
  });
});

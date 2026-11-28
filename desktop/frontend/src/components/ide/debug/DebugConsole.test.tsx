/*
 * The Debug Console's input (module-4-debug DESIGN §3.12): Enter evaluates once, an input method's
 * Enter only confirms its candidate, ↑ / ↓ walk the session's earlier expressions and give back the
 * draft, and a console that cannot evaluate says why. "Run code" says it needs the grant.
 */
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { copy } from "../../../lib/i18n/app-copy";
import type { ProgramDebugSession } from "../../../lib/program-debug-types";
import { DebugConsole } from "./DebugConsole";
import type { DebugConsole as ConsoleState } from "./useDebugConsole";
import type { IdeDebug } from "./useIdeDebug";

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

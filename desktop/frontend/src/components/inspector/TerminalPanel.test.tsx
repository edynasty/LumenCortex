import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copy } from "../../lib/i18n/app-copy";

// xterm draws to a canvas jsdom does not have; the stand-in keeps what the panel relies on: one data
// listener (what the person types), focus and a size.
const terminals = vi.hoisted(() => [] as { type: (data: string) => void; focused: number }[]);
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80;
    rows = 24;
    options: Record<string, unknown> = {};
    private listener: (data: string) => void = () => undefined;
    constructor() {
      terminals.push({ type: (data) => this.listener(data), focused: 0 });
    }
    loadAddon() {}
    open() {}
    reset() {}
    write() {}
    dispose() {}
    focus() {
      terminals[terminals.length - 1].focused += 1;
    }
    onData(listener: (data: string) => void) {
      this.listener = listener;
      return { dispose: () => undefined };
    }
  },
}));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));
vi.mock("@xterm/xterm/css/xterm.css", () => ({}));
const mocks = vi.hoisted(() => ({ terminalWrite: vi.fn(), terminalClose: vi.fn(), terminalResize: vi.fn() }));
vi.mock("../../lib/bridge", () => ({
  bridge: { terminalWrite: mocks.terminalWrite, terminalClose: mocks.terminalClose, terminalResize: mocks.terminalResize },
  onTerminalOutput: () => () => undefined,
  onTerminalExit: () => () => undefined,
}));

import TerminalPanel from "./TerminalPanel";

const checkout = { key: "", name: "Project checkout", path: "/repo" };

function deferred() {
  let resolve: (id: string) => void = () => undefined;
  const promise = new Promise<string>((done) => (resolve = done));
  return { promise, resolve };
}

describe("TerminalPanel", () => {
  beforeEach(() => {
    // jsdom has no ResizeObserver; the panel refits on resize, which these tests do not exercise.
    vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
    terminals.length = 0;
    for (const mock of Object.values(mocks)) mock.mockReset().mockResolvedValue(undefined);
  });
  afterEach(() => vi.unstubAllGlobals());

  // "New terminal" hands the keyboard to the new shell at once; what is typed before Core has started it
  // reaches it, in order, instead of being dropped.
  it("sends what is typed while the shell starts to the shell once it exists", async () => {
    const first = deferred();
    const start = vi.fn(() => first.promise);
    render(<TerminalPanel workspace="/repo" workspaceOpen checkout={checkout} start={start} trust={{ trusted: true, trusting: false, onTrust: async () => "" }} visible focusRequest={0} onClose={() => undefined} labels={copy.en} />);
    expect(start).toHaveBeenCalledOnce();

    terminals[0].type("ls");
    terminals[0].type("\r");
    expect(mocks.terminalWrite).not.toHaveBeenCalled();
    await act(async () => first.resolve("term-1"));
    expect(mocks.terminalWrite).toHaveBeenCalledExactlyOnceWith("term-1", "ls\r");

    terminals[0].type("pwd");
    expect(mocks.terminalWrite).toHaveBeenLastCalledWith("term-1", "pwd");
  });

  it("drops what was typed for a shell that a newer one replaced, and the new shell takes the keyboard", async () => {
    const first = deferred();
    const second = deferred();
    const start = vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    render(<TerminalPanel workspace="/repo" workspaceOpen checkout={checkout} start={start} trust={{ trusted: true, trusting: false, onTrust: async () => "" }} visible focusRequest={0} onClose={() => undefined} labels={copy.en} />);
    terminals[0].type("old");
    const focusedBefore = terminals[0].focused;

    act(() => screen.getByRole("button", { name: "Terminal actions" }).click());
    act(() => screen.getByRole("menuitem", { name: /^Restart terminal/ }).click());
    expect(start).toHaveBeenCalledTimes(2);
    expect(terminals[0].focused).toBe(focusedBefore + 1);
    terminals[0].type("new");
    await act(async () => first.resolve("term-old"));
    await act(async () => second.resolve("term-new"));

    expect(mocks.terminalClose).toHaveBeenCalledWith("term-old");
    expect(mocks.terminalWrite.mock.calls).toEqual([["term-new", "new"]]);
  });
});

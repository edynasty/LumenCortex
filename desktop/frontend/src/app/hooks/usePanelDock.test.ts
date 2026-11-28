import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkbenchMode } from "../../workbench/store/types";
import { usePanelDock } from "./usePanelDock";

function button(name: string) {
  const element = document.createElement("button");
  element.textContent = name;
  document.body.append(element);
  return element;
}

const dock = (mode: WorkbenchMode = "agents") =>
  renderHook(({ mode }: { mode: WorkbenchMode }) => usePanelDock(mode), { initialProps: { mode } });

describe("usePanelDock", () => {
  beforeEach(() => {
    vi.spyOn(window, "requestAnimationFrame").mockImplementation((callback) => {
      callback(0);
      return 0;
    });
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.replaceChildren();
  });

  it("keeps one terminal and each workspace's own open state", () => {
    const { result, rerender } = dock();
    act(() => result.current.setOpen(true));
    expect(result.current).toMatchObject({ open: true, terminalMounted: true, terminalFocus: 1, shown: "terminal" });
    rerender({ mode: "ide" });
    expect(result.current).toMatchObject({ open: false, terminalMounted: true, terminalFocus: 1 });
  });

  // Each workspace opens and closes its own panel, so each returns focus to where it was in that
  // workspace: closing in Agents must not depend on what the IDE's panel did meanwhile.
  it("returns focus, on close, to where it was when that workspace opened its panel", () => {
    const composer = button("composer");
    const explorer = button("explorer");
    const { result, rerender } = dock();
    composer.focus();
    act(() => result.current.setOpen(true));
    rerender({ mode: "ide" });
    explorer.focus();
    act(() => result.current.setOpen(true));
    act(() => result.current.setOpen(false));
    expect(explorer).toHaveFocus();
    rerender({ mode: "agents" });
    explorer.blur();
    act(() => result.current.setOpen(false));
    expect(composer).toHaveFocus();
  });

  // Starting a shell is a Core call and a process (module-4-debug DESIGN §3.12).
  it("opens the Debug Console without mounting the terminal", () => {
    const { result } = dock("ide");
    act(() => result.current.toggleConsole());
    expect(result.current).toMatchObject({ open: true, shown: "console", consoleMounted: true, terminalMounted: false, consoleFocus: 1, terminalFocus: 0 });
  });

  it("⌃` brings the terminal in front of the console, then closes it; ⌘J reopens the last view", () => {
    const { result } = dock("ide");
    act(() => result.current.toggleConsole());
    act(() => result.current.toggleTerminal());
    expect(result.current).toMatchObject({ open: true, shown: "terminal", terminalMounted: true });
    act(() => result.current.toggleTerminal());
    expect(result.current.open).toBe(false);
    act(() => result.current.setOpen(true));
    expect(result.current).toMatchObject({ open: true, shown: "terminal" });
  });

  it("⇧⌘Y closes the console it shows, and from Agents opens the IDE's panel, not the Agents one", () => {
    const { result, rerender } = dock("ide");
    act(() => result.current.toggleConsole());
    act(() => result.current.toggleConsole());
    expect(result.current.open).toBe(false);
    rerender({ mode: "agents" });
    act(() => result.current.toggleConsole());
    expect(result.current).toMatchObject({ open: false, shown: "terminal", terminalMounted: false });
    rerender({ mode: "ide" });
    expect(result.current).toMatchObject({ open: true, shown: "console" });
  });

  // A second request while open (a tab clicked) must not make "close" return focus into the panel.
  it("remembers where focus was only when the panel opens", () => {
    const editor = button("editor");
    const inside = button("console input");
    const { result } = dock("ide");
    editor.focus();
    act(() => result.current.show("console"));
    inside.focus();
    act(() => result.current.show("terminal"));
    act(() => result.current.setOpen(false));
    expect(editor).toHaveFocus();
  });

  // D42c-IR-F02: ⇧⌘Y from Agents opens the IDE's panel before the IDE is in front. The place to come
  // back to is where the IDE puts focus on arrival (useModeFocus), not the Agents element left behind.
  it("from Agents, remembers where the IDE put focus on arrival, not the Agents element", () => {
    const composer = button("composer");
    const editor = button("editor");
    const inside = button("console input");
    const { result, rerender } = dock("agents");
    composer.focus();
    act(() => result.current.toggleConsole());
    // The switch lands: the IDE takes focus (useModeFocus, a child's layout effect, runs first).
    editor.focus();
    rerender({ mode: "ide" });
    inside.focus();
    act(() => result.current.toggleConsole());
    expect(result.current.open).toBe(false);
    expect(editor).toHaveFocus();
  });
});


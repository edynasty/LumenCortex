import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { workbench } from "../../workbench/store/store";
import { DEFAULT_KEYBINDINGS, type CommandId } from "../../workbench/commands/default-keybindings";
import { resolveKeybinding } from "../../workbench/commands/keymap";

const native = vi.hoisted(() => ({ installed: false }));
vi.mock("../../lib/native-menu", () => ({ nativeMenuInstalled: () => native.installed }));

import { keyContext, modalOpen, useKeybindings } from "./useKeybindings";

function press(init: KeyboardEventInit & { key: string; code?: string }, target: EventTarget = window) {
  const event = new KeyboardEvent("keydown", { cancelable: true, bubbles: true, ...init });
  target.dispatchEvent(event);
  return event;
}

function release(key: string) {
  window.dispatchEvent(new KeyboardEvent("keyup", { key }));
}

function setup(run: (command: CommandId) => boolean = () => true) {
  return renderHook(() => useKeybindings({ context: () => keyContext(true, true), run }));
}

function openTabs(...keys: string[]) {
  for (const key of keys) workbench.dispatch({ type: "open", ref: { kind: "thread", key } });
}

beforeEach(() => {
  native.installed = false;
  // A fresh project per test: saved tabs of an earlier test would otherwise be restored.
  workbench.load(`keymap-${Math.random()}`);
});

afterEach(() => {
  workbench.load("");
  document.body.innerHTML = "";
});

describe("useKeybindings", () => {
  it("runs a bound key's command and prevents the key", () => {
    const run = vi.fn(() => true);
    setup(run);
    const event = press({ key: "2", metaKey: true });
    expect(run).toHaveBeenCalledWith("workbench.tab.goTo.2");
    expect(event.defaultPrevented).toBe(true);
  });

  it("leaves an unbound key untouched", () => {
    const run = vi.fn(() => true);
    setup(run);
    const event = press({ key: "q", metaKey: true });
    expect(run).not.toHaveBeenCalled();
    expect(event.defaultPrevented).toBe(false);
  });

  it("ignores a native-menu key while the menu is installed, and handles it when not", () => {
    const run = vi.fn(() => true);
    setup(run);
    native.installed = true;
    expect(press({ key: "w", metaKey: true }).defaultPrevented).toBe(false);
    expect(run).not.toHaveBeenCalled();
    native.installed = false;
    expect(press({ key: "w", metaKey: true }).defaultPrevented).toBe(true);
    expect(run).toHaveBeenCalledWith("workbench.tab.close");
  });

  // Every shortcut the menu bar owns stands down while the menu is installed, so a menu command never
  // runs twice (once from AppKit, once from the webview). The keys are written out by hand.
  it.each([
    ["n", {}], ["t", {}], ["w", {}], ["t", { shiftKey: true }], [",", {}],
    ["1", { ctrlKey: true }], ["2", { ctrlKey: true }],
    ["k", {}], ["p", {}], ["b", {}], ["j", {}],
  ] as const)("leaves ⌘%s %o to the installed menu bar", (key, extra) => {
    const run = vi.fn(() => true);
    setup(run);
    native.installed = true;
    expect(press({ key, metaKey: true, ...extra }).defaultPrevented).toBe(false);
    expect(run).not.toHaveBeenCalled();
  });

  it("with focus inside xterm only inTerminal bindings run", () => {
    const run = vi.fn(() => true);
    setup(run);
    const xterm = document.createElement("div");
    xterm.className = "xterm";
    const textarea = document.createElement("textarea");
    xterm.append(textarea);
    document.body.append(xterm);
    textarea.focus();
    press({ key: "2", metaKey: true }, textarea);
    expect(run).not.toHaveBeenCalled();
    press({ key: "w", metaKey: true }, textarea);
    expect(run).toHaveBeenCalledWith("workbench.tab.close");
  });

  it("⌥⌘→ does not run while a text field has focus", () => {
    const run = vi.fn(() => true);
    setup(run);
    const field = document.createElement("textarea");
    document.body.append(field);
    field.focus();
    const event = press({ key: "ArrowRight", code: "ArrowRight", metaKey: true, altKey: true }, field);
    expect(run).not.toHaveBeenCalled();
    expect(event.defaultPrevented).toBe(false);
  });

  it("leaves the event alone when run reports that nothing happened", () => {
    setup(() => false);
    expect(press({ key: "2", metaKey: true }).defaultPrevented).toBe(false);
  });

  it("ignores IME composition", () => {
    const run = vi.fn(() => true);
    setup(run);
    press({ key: "2", metaKey: true, isComposing: true } as KeyboardEventInit & { key: string });
    expect(run).not.toHaveBeenCalled();
  });

  it("Control+Tab twice then releasing Control lands on the third most recent tab and commits the order", () => {
    openTabs("a", "b");
    // mru after the opens: b, a, home. Active is b.
    const b = workbench.getState().agents.activeTabId;
    const aId = workbench.getState().agents.tabs.find((tab) => tab.ref.key === "a")!.id;
    setup();
    press({ key: "Tab", ctrlKey: true });
    press({ key: "Tab", ctrlKey: true });
    expect(workbench.getState().agents.activeTabId).toBe("t1");
    release("Control");
    expect(workbench.getState().agents.activeTabId).toBe("t1");
    expect(workbench.getState().agents.mru[0]).toBe("t1");
    expect(workbench.getState().agents.mru[1]).toBe(b);
    expect(workbench.getState().agents.mru[2]).toBe(aId);
  });

  it("Control+Tab changes nothing while a modal layer is open, and cycles again once it closes", () => {
    openTabs("a", "b");
    const before = workbench.getState().agents.activeTabId;
    setup();
    const dialog = document.createElement("div");
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    document.body.append(dialog);
    const blocked = press({ key: "Tab", ctrlKey: true });
    expect(blocked.defaultPrevented).toBe(false);
    expect(workbench.getState().agents.activeTabId).toBe(before);
    dialog.remove();
    expect(press({ key: "Tab", ctrlKey: true }).defaultPrevented).toBe(true);
    expect(workbench.getState().agents.activeTabId).not.toBe(before);
    release("Control");
  });

  it("with fewer than two tabs Control+Tab is left alone", () => {
    setup();
    expect(press({ key: "Tab", ctrlKey: true }).defaultPrevented).toBe(false);
  });

  it("ends a cycle on window blur without committing a stale choice", () => {
    openTabs("a", "b");
    setup();
    act(() => {
      press({ key: "Tab", ctrlKey: true });
      window.dispatchEvent(new Event("blur"));
    });
    expect(workbench.getState().agents.mru[0]).toBe(workbench.getState().agents.activeTabId);
  });
});

describe("modalOpen", () => {
  function dialog(attrs: Record<string, string> = {}, wrap?: (el: HTMLElement) => HTMLElement) {
    const el = document.createElement("div");
    el.setAttribute("role", "dialog");
    el.setAttribute("aria-modal", "true");
    for (const [key, value] of Object.entries(attrs)) el.setAttribute(key, value);
    const host = wrap ? wrap(el) : el;
    document.body.append(host);
    return el;
  }

  it("is false with nothing open", () => {
    expect(modalOpen()).toBe(false);
  });

  it("is true for an open dialog", () => {
    dialog();
    expect(modalOpen()).toBe(true);
  });

  it("is false when the dialog or an ancestor is hidden", () => {
    dialog({ hidden: "" });
    expect(modalOpen()).toBe(false);
    document.body.innerHTML = "";
    dialog({}, (el) => {
      const layer = document.createElement("div");
      layer.hidden = true;
      layer.append(el);
      return layer;
    });
    expect(modalOpen()).toBe(false);
  });

  it("is false when the dialog or an ancestor is inert", () => {
    dialog({ inert: "" });
    expect(modalOpen()).toBe(false);
    document.body.innerHTML = "";
    dialog({}, (el) => {
      const outer = document.createElement("div");
      outer.setAttribute("inert", "");
      outer.append(el);
      return outer;
    });
    expect(modalOpen()).toBe(false);
  });

  it("is false while its own or its layer's exit is playing (data-state closed)", () => {
    dialog({ "data-state": "closed" });
    expect(modalOpen()).toBe(false);
    document.body.innerHTML = "";
    dialog({}, (el) => {
      const layer = document.createElement("div");
      layer.className = "modal-layer";
      layer.setAttribute("data-state", "closed");
      layer.append(el);
      return layer;
    });
    expect(modalOpen()).toBe(false);
  });
});

describe("keyContext", () => {
  it("reads focus: terminal, input and contenteditable", () => {
    const xterm = document.createElement("div");
    xterm.className = "xterm";
    const term = document.createElement("textarea");
    xterm.append(term);
    document.body.append(xterm);
    term.focus();
    expect(keyContext(true, false)).toMatchObject({ terminalFocus: true, inputFocus: false });

    const field = document.createElement("input");
    document.body.append(field);
    field.focus();
    expect(keyContext(true, false)).toMatchObject({ terminalFocus: false, inputFocus: true });

    const editable = document.createElement("div");
    editable.contentEditable = "true";
    document.body.append(editable);
    editable.focus();
    expect(keyContext(true, false)).toMatchObject({ inputFocus: true });
  });

  it("does not count the IDE's code editor as a text field, so ⌥⌘←/→ still move between editors", () => {
    const code = document.createElement("div");
    code.className = "monaco-editor";
    const input = document.createElement("textarea");
    code.append(input);
    document.body.append(code);
    input.focus();
    expect(keyContext(true, false)).toMatchObject({ terminalFocus: false, inputFocus: false });
    const binding = resolveKeybinding(DEFAULT_KEYBINDINGS, "alt+cmd+right", keyContext(true, false));
    expect(binding?.command).toBe("workbench.tab.next");
    code.remove();
  });
});

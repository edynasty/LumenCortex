import { afterEach, describe, expect, it, vi } from "vitest";
import { DEFAULT_KEYBINDINGS } from "../workbench/commands/default-keybindings";
import { normalizeChord } from "../workbench/commands/keymap";

const setMenuLocale = vi.fn();
vi.mock("./bridge", () => ({ bridge: { setMenuLocale: (locale: string) => setMenuLocale(locale) } }));

import { installNativeMenu, menuCommandId, nativeMenuInstalled, NATIVE_MENU_ITEMS } from "./native-menu";

// The expectations below are written out by hand on purpose (DT-DR-04, DT01-F01): they are the product's
// menu, not a copy of native-menu.json, so a wrong edit to the file fails here instead of passing with it.

/** All twelve items of the File and View menus, in menu order, with the command each runs. */
const EXPECTED_MENU: [item: string, command: string][] = [
  ["new-thread", "session.new"],
  ["new-tab", "workbench.tab.new"],
  ["close-tab", "workbench.tab.close"],
  ["reopen-tab", "workbench.tab.reopenClosed"],
  ["settings", "app.settings"],
  ["mode-agents", "workbench.mode.agents"],
  ["mode-ide", "workbench.mode.ide"],
  ["palette", "workbench.palette.commands"],
  ["quick-open", "ide.quickOpen"],
  ["toggle-sidebar", "workbench.view.toggleSidebar"],
  ["toggle-panel", "workbench.view.togglePanel"],
  ["reset-layout", "workbench.view.resetLayout"],
];

/** The eleven items that carry a shortcut, and the chord each shows. reset-layout has none. */
const EXPECTED_SHORTCUTS: Record<string, string> = {
  "new-thread": "mod+n",
  "new-tab": "mod+t",
  "close-tab": "mod+w",
  "reopen-tab": "shift+mod+t",
  settings: "mod+,",
  "mode-agents": "ctrl+cmd+1",
  "mode-ide": "ctrl+cmd+2",
  palette: "mod+k",
  "quick-open": "mod+p",
  "toggle-sidebar": "mod+b",
  "toggle-panel": "mod+j",
};

describe("native menu installation", () => {
  afterEach(() => setMenuLocale.mockReset());

  it("reports installed only while Go reports a native menu", async () => {
    setMenuLocale.mockResolvedValue(false);
    await installNativeMenu("zh-CN");
    expect(nativeMenuInstalled()).toBe(false);

    setMenuLocale.mockResolvedValue(true);
    await installNativeMenu("en");
    expect(setMenuLocale).toHaveBeenLastCalledWith("en");
    expect(nativeMenuInstalled()).toBe(true);
  });

  it("a failing bridge call leaves the webview handling its keys", async () => {
    setMenuLocale.mockResolvedValue(true);
    await installNativeMenu("en");
    setMenuLocale.mockRejectedValue(new Error("no bridge"));
    await installNativeMenu("en");
    expect(nativeMenuInstalled()).toBe(false);
  });
});

describe("the menu declaration", () => {
  it("declares exactly the twelve menu items, in order, each running its command", () => {
    expect(NATIVE_MENU_ITEMS.map((item) => [item.id, item.command])).toEqual(EXPECTED_MENU);
    for (const [item, command] of EXPECTED_MENU) expect(menuCommandId(item)).toBe(command);
  });

  it("ignores an item id this build does not declare", () => {
    expect(menuCommandId("format-disk")).toBeUndefined();
  });

  it("gives every item a title in both languages", () => {
    for (const item of NATIVE_MENU_ITEMS) {
      expect(item.labels["zh-CN"].length, item.id).toBeGreaterThan(0);
      expect(item.labels.en.length, item.id).toBeGreaterThan(0);
    }
  });

  it("gives eleven items a shortcut and leaves reset-layout without one", () => {
    const withShortcut = Object.fromEntries(NATIVE_MENU_ITEMS.filter((item) => item.accelerator !== null).map((item) => [item.id, item.accelerator]));
    expect(withShortcut).toEqual(EXPECTED_SHORTCUTS);
    expect(NATIVE_MENU_ITEMS.find((item) => item.id === "reset-layout")?.accelerator).toBeNull();
  });
});

describe("menu shortcuts and the keymap", () => {
  const nativeRows = DEFAULT_KEYBINDINGS.filter((row) => row.native);

  it("marks exactly the menu's shortcut rows native, with the same chord", () => {
    const fromKeymap = nativeRows.map((row) => `${row.command} ${normalizeChord(row.key)}`).sort();
    const fromMenu = NATIVE_MENU_ITEMS.filter((item) => item.accelerator !== null)
      .map((item) => `${item.command} ${normalizeChord(item.accelerator!)}`).sort();
    expect(fromKeymap).toEqual(fromMenu);
    expect(nativeRows).toHaveLength(11);
  });

  it("keeps reset-layout a menu-only command: no native key row", () => {
    expect(DEFAULT_KEYBINDINGS.some((row) => row.command === "workbench.view.resetLayout")).toBe(false);
  });
});

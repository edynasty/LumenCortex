import { afterEach, describe, expect, it, vi } from "vitest";
import type { MenuCommand } from "./bridge";
import { DEFAULT_KEYBINDINGS } from "../workbench/commands/default-keybindings";

const setMenuLocale = vi.fn();
vi.mock("./bridge", () => ({ bridge: { setMenuLocale: (locale: string) => setMenuLocale(locale) } }));

import { installNativeMenu, menuCommandId, nativeMenuInstalled } from "./native-menu";

const MENU_COMMANDS: MenuCommand[] = [
  "new-thread", "new-tab", "close-tab", "reopen-tab", "settings", "palette", "toggle-sidebar", "toggle-panel",
  "mode-agents", "mode-ide", "quick-open",
];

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

describe("menu commands and the keymap", () => {
  it("maps every menu command to a keymap command", () => {
    expect(MENU_COMMANDS.map(menuCommandId)).toEqual([
      "session.new", "workbench.tab.new", "workbench.tab.close", "workbench.tab.reopenClosed",
      "app.settings", "workbench.palette.commands", "workbench.view.toggleSidebar", "workbench.view.togglePanel",
      "workbench.mode.agents", "workbench.mode.ide", "ide.quickOpen",
    ]);
  });

  it("agrees with the native rows of the keymap in both directions", () => {
    const native = new Set(DEFAULT_KEYBINDINGS.filter((row) => row.native).map((row) => row.command));
    const fromMenu = new Set(MENU_COMMANDS.map(menuCommandId));
    expect([...native].sort()).toEqual([...fromMenu].sort());
  });
});

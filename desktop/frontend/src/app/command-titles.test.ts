import { describe, expect, it } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import { DEFAULT_KEYBINDINGS, type CommandId } from "../workbench/commands/default-keybindings";
import { COMMAND_META, isCommandId } from "../workbench/contributions/commands";
import { commandCategory, commandTitle } from "./command-titles";

const ALL_COMMANDS: CommandId[] = [
  "workbench.palette.commands", "app.settings", "session.new", "workbench.tab.new", "workbench.tab.close",
  "workbench.tab.reopenClosed", "workbench.tab.nextRecent", "workbench.tab.previousRecent", "workbench.tab.next",
  "workbench.tab.previous", "workbench.tab.goTo.1", "workbench.tab.goTo.2", "workbench.tab.goTo.3",
  "workbench.tab.goTo.4", "workbench.tab.goTo.5", "workbench.tab.goTo.6", "workbench.tab.goTo.7",
  "workbench.tab.goTo.8", "workbench.tab.goToLast", "workbench.navigate.back", "workbench.navigate.forward",
  "workbench.view.toggleSidebar", "workbench.view.toggleAuxiliary", "workbench.view.toggleChanges", "workbench.view.togglePanel",
  "workbench.view.toggleTerminal", "workbench.view.toggleDebugConsole",
  "workbench.view.resetLayout", "workbench.view.focusNextRegion", "workbench.view.focusPreviousRegion",
  "workbench.tab.closeOthers", "workbench.tab.closeToRight", "workbench.tab.closeAll", "workbench.tab.pin", "workbench.tab.unpin",
  "debug.start", "debug.stop", "debug.stepOver", "debug.stepInto", "debug.stepOut", "debug.toggleBreakpoint",
  "workbench.mode.agents", "workbench.mode.ide", "ide.quickOpen", "ide.view.explorer", "ide.view.search", "ide.view.scm", "ide.view.debug",
  "agent.ask", "composer.focus", "composer.pickModel", "settings.search", "sessions.search",
];

describe("command titles and categories", () => {
  it.each(["en", "zh-CN"] as const)("gives every command a non-empty %s title", (locale) => {
    for (const id of ALL_COMMANDS) expect(commandTitle(id, copy[locale]).length, id).toBeGreaterThan(0);
  });

  it("declares every command exactly once in COMMAND_META", () => {
    expect(Object.keys(COMMAND_META).sort()).toEqual([...ALL_COMMANDS].sort());
    expect(isCommandId("session.new")).toBe(true);
    expect(isCommandId("toString")).toBe(false);
    expect(isCommandId("plugin:session.new")).toBe(false);
  });

  it("keeps each command in the group the shortcuts pane has always shown it under", () => {
    expect(commandCategory("agent.ask")).toBe("app");
    expect(commandCategory("workbench.tab.pin")).toBe("tabs");
    expect(commandCategory("ide.quickOpen")).toBe("navigation");
    expect(commandCategory("ide.view.scm")).toBe("view");
    expect(commandCategory("workbench.view.resetLayout")).toBe("view");
    expect(commandCategory("debug.toggleBreakpoint")).toBe("debug");
    expect(commandTitle("ide.view.explorer", copy.en).length).toBeGreaterThan(0);
  });

  it("gives every command a category", () => {
    for (const id of ALL_COMMANDS) expect(["tabs", "navigation", "view", "debug", "app"]).toContain(commandCategory(id));
  });

  it("covers every command that has a default key", () => {
    for (const row of DEFAULT_KEYBINDINGS) expect(ALL_COMMANDS).toContain(row.command);
  });

  it("substitutes the tab number for the goTo commands", () => {
    expect(commandTitle("workbench.tab.goTo.3", copy.en)).toBe("Tab 3");
    expect(commandTitle("workbench.tab.goTo.3", copy["zh-CN"])).toBe("第 3 个标签页");
  });
});

import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { CommandId } from "../commands/default-keybindings";
import { ideViewForCommand } from "./views";

// The one declaration of each built-in command's presentation (WORKBENCH_EXTENSION_DESIGN.md §4.1, DT-01a).
// Running a command stays in useWorkspaceCommands' exhaustive switch; this table only says what a
// command is called and where the shortcuts pane lists it. `satisfies Record<CommandId, …>` makes a
// missing or unknown command a compile error, the same guard the two former switches gave.

export type CommandCategory = "tabs" | "navigation" | "view" | "debug" | "app";

export type CommandMeta = {
  category: CommandCategory;
  title: (labels: AppCopy) => string;
};

const goTo = (n: number): CommandMeta => ({
  category: "tabs",
  title: (labels) => fill(labels.cmdGoToTab, { n }),
});

const ideView = (id: CommandId): CommandMeta => ({
  category: "view",
  title: (labels) => ideViewForCommand(id)!.title(labels),
});

export const COMMAND_META = {
  "workbench.palette.commands": { category: "app", title: (l) => l.cmdPalette },
  "app.settings": { category: "app", title: (l) => l.cmdSettings },
  "session.new": { category: "app", title: (l) => l.cmdNewThread },
  "agent.ask": { category: "app", title: (l) => l.askAgent },
  "composer.focus": { category: "app", title: (l) => l.cmdFocusComposer },
  "composer.pickModel": { category: "app", title: (l) => l.cmdPickModel },
  "settings.search": { category: "app", title: (l) => l.cmdSettingsSearch },
  "sessions.search": { category: "app", title: (l) => l.cmdSessionsSearch },

  "workbench.tab.new": { category: "tabs", title: (l) => l.cmdNewTab },
  "workbench.tab.close": { category: "tabs", title: (l) => l.tabClose },
  "workbench.tab.reopenClosed": { category: "tabs", title: (l) => l.tabReopenClosed },
  "workbench.tab.nextRecent": { category: "tabs", title: (l) => l.cmdNextRecentTab },
  "workbench.tab.previousRecent": { category: "tabs", title: (l) => l.cmdPreviousRecentTab },
  "workbench.tab.next": { category: "tabs", title: (l) => l.cmdNextTab },
  "workbench.tab.previous": { category: "tabs", title: (l) => l.cmdPreviousTab },
  "workbench.tab.goTo.1": goTo(1),
  "workbench.tab.goTo.2": goTo(2),
  "workbench.tab.goTo.3": goTo(3),
  "workbench.tab.goTo.4": goTo(4),
  "workbench.tab.goTo.5": goTo(5),
  "workbench.tab.goTo.6": goTo(6),
  "workbench.tab.goTo.7": goTo(7),
  "workbench.tab.goTo.8": goTo(8),
  "workbench.tab.goToLast": { category: "tabs", title: (l) => l.cmdGoToLastTab },
  "workbench.tab.closeOthers": { category: "tabs", title: (l) => l.tabCloseOthers },
  "workbench.tab.closeToRight": { category: "tabs", title: (l) => l.tabCloseToRight },
  "workbench.tab.closeAll": { category: "tabs", title: (l) => l.tabCloseAll },
  "workbench.tab.pin": { category: "tabs", title: (l) => l.tabPin },
  "workbench.tab.unpin": { category: "tabs", title: (l) => l.tabUnpin },

  "workbench.navigate.back": { category: "navigation", title: (l) => l.navBack },
  "workbench.navigate.forward": { category: "navigation", title: (l) => l.navForward },
  "ide.quickOpen": { category: "navigation", title: (l) => l.ideQuickOpen },
  "workbench.view.focusNextRegion": { category: "navigation", title: (l) => l.cmdFocusNextRegion },
  "workbench.view.focusPreviousRegion": { category: "navigation", title: (l) => l.cmdFocusPreviousRegion },

  "workbench.view.toggleSidebar": { category: "view", title: (l) => l.cmdToggleSidebar },
  "workbench.view.toggleAuxiliary": { category: "view", title: (l) => l.cmdToggleInspector },
  "workbench.view.toggleChanges": { category: "view", title: (l) => l.cmdToggleChanges },
  "workbench.view.togglePanel": { category: "view", title: (l) => l.cmdTogglePanel },
  "workbench.view.toggleTerminal": { category: "view", title: (l) => l.cmdToggleTerminal },
  "workbench.view.toggleDebugConsole": { category: "view", title: (l) => l.cmdToggleDebugConsole },
  "workbench.view.resetLayout": { category: "view", title: (l) => l.cmdResetLayout },
  "workbench.mode.agents": { category: "view", title: (l) => l.modeAgentsView },
  "workbench.mode.ide": { category: "view", title: (l) => l.modeIdeView },
  "ide.view.explorer": ideView("ide.view.explorer"),
  "ide.view.search": ideView("ide.view.search"),
  "ide.view.scm": ideView("ide.view.scm"),
  "ide.view.debug": ideView("ide.view.debug"),

  "debug.start": { category: "debug", title: (l) => l.cmdDebugStart },
  "debug.stop": { category: "debug", title: (l) => l.rdStop },
  "debug.stepOver": { category: "debug", title: (l) => l.rdStepOver },
  "debug.stepInto": { category: "debug", title: (l) => l.rdStepInto },
  "debug.stepOut": { category: "debug", title: (l) => l.rdStepOut },
  "debug.toggleBreakpoint": { category: "debug", title: (l) => l.cmdToggleBreakpoint },
} satisfies Record<CommandId, CommandMeta>;

/** Whether a string names a built-in command. Used where ids arrive as data (the native menu file). */
export function isCommandId(value: string): value is CommandId {
  return Object.prototype.hasOwnProperty.call(COMMAND_META, value);
}

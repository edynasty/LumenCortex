import type { AppCopy } from "../lib/i18n/app-copy";
import type { CommandId } from "../workbench/commands/default-keybindings";
import { ideViewForCommand } from "../workbench/contributions/views";

export type CommandCategory = "tabs" | "navigation" | "view" | "debug" | "app";

/** The title a command shows in the keyboard shortcuts pane. */
export function commandTitle(id: CommandId, labels: AppCopy): string {
  switch (id) {
    case "workbench.palette.commands": return labels.cmdPalette;
    case "app.settings": return labels.cmdSettings;
    case "session.new": return labels.cmdNewThread;
    case "workbench.tab.new": return labels.cmdNewTab;
    case "workbench.tab.close": return labels.tabClose;
    case "workbench.tab.reopenClosed": return labels.tabReopenClosed;
    case "workbench.tab.nextRecent": return labels.cmdNextRecentTab;
    case "workbench.tab.previousRecent": return labels.cmdPreviousRecentTab;
    case "workbench.tab.next": return labels.cmdNextTab;
    case "workbench.tab.previous": return labels.cmdPreviousTab;
    case "workbench.tab.goTo.1":
    case "workbench.tab.goTo.2":
    case "workbench.tab.goTo.3":
    case "workbench.tab.goTo.4":
    case "workbench.tab.goTo.5":
    case "workbench.tab.goTo.6":
    case "workbench.tab.goTo.7":
    case "workbench.tab.goTo.8":
      return labels.cmdGoToTab.replace("{n}", id.slice("workbench.tab.goTo.".length));
    case "workbench.tab.goToLast": return labels.cmdGoToLastTab;
    case "workbench.navigate.back": return labels.navBack;
    case "workbench.navigate.forward": return labels.navForward;
    case "workbench.view.toggleSidebar": return labels.cmdToggleSidebar;
    case "workbench.view.toggleAuxiliary": return labels.cmdToggleInspector;
    case "workbench.view.togglePanel": return labels.cmdTogglePanel;
    case "workbench.view.toggleTerminal": return labels.cmdToggleTerminal;
    case "workbench.view.toggleDebugConsole": return labels.cmdToggleDebugConsole;
    case "workbench.view.resetLayout": return labels.cmdResetLayout;
    case "workbench.view.focusNextRegion": return labels.cmdFocusNextRegion;
    case "workbench.view.focusPreviousRegion": return labels.cmdFocusPreviousRegion;
    case "workbench.tab.closeOthers": return labels.tabCloseOthers;
    case "workbench.tab.closeToRight": return labels.tabCloseToRight;
    case "workbench.tab.closeAll": return labels.tabCloseAll;
    case "workbench.tab.pin": return labels.tabPin;
    case "workbench.tab.unpin": return labels.tabUnpin;
    case "workbench.mode.agents": return labels.modeAgentsView;
    case "workbench.mode.ide": return labels.modeIdeView;
    case "ide.quickOpen": return labels.ideQuickOpen;
    case "ide.view.explorer":
    case "ide.view.search":
    case "ide.view.scm":
    case "ide.view.debug":
      return ideViewForCommand(id)!.title(labels);
    case "debug.start": return labels.cmdDebugStart;
    case "debug.stop": return labels.rdStop;
    case "debug.stepOver": return labels.rdStepOver;
    case "debug.stepInto": return labels.rdStepInto;
    case "debug.stepOut": return labels.rdStepOut;
    case "debug.toggleBreakpoint": return labels.cmdToggleBreakpoint;
    case "agent.ask": return labels.askAgent;
    case "settings.search": return labels.cmdSettingsSearch;
    case "sessions.search": return labels.cmdSessionsSearch;
    default: {
      const exhaustive: never = id;
      return exhaustive;
    }
  }
}

/** The group a command sits under in the keyboard shortcuts pane. */
export function commandCategory(id: CommandId): CommandCategory {
  switch (id) {
    case "workbench.palette.commands":
    case "app.settings":
    case "session.new":
    case "agent.ask":
    case "settings.search":
    case "sessions.search":
      return "app";
    case "workbench.tab.new":
    case "workbench.tab.close":
    case "workbench.tab.reopenClosed":
    case "workbench.tab.nextRecent":
    case "workbench.tab.previousRecent":
    case "workbench.tab.next":
    case "workbench.tab.previous":
    case "workbench.tab.goTo.1":
    case "workbench.tab.goTo.2":
    case "workbench.tab.goTo.3":
    case "workbench.tab.goTo.4":
    case "workbench.tab.goTo.5":
    case "workbench.tab.goTo.6":
    case "workbench.tab.goTo.7":
    case "workbench.tab.goTo.8":
    case "workbench.tab.goToLast":
    case "workbench.tab.closeOthers":
    case "workbench.tab.closeToRight":
    case "workbench.tab.closeAll":
    case "workbench.tab.pin":
    case "workbench.tab.unpin":
      return "tabs";
    case "workbench.navigate.back":
    case "workbench.navigate.forward":
    case "ide.quickOpen":
    case "workbench.view.focusNextRegion":
    case "workbench.view.focusPreviousRegion":
      return "navigation";
    case "workbench.view.toggleSidebar":
    case "workbench.view.toggleAuxiliary":
    case "workbench.view.togglePanel":
    case "workbench.view.toggleTerminal":
    case "workbench.view.toggleDebugConsole":
    case "workbench.view.resetLayout":
    case "workbench.mode.agents":
    case "workbench.mode.ide":
    case "ide.view.explorer":
    case "ide.view.search":
    case "ide.view.scm":
    case "ide.view.debug":
      return "view";
    case "debug.start":
    case "debug.stop":
    case "debug.stepOver":
    case "debug.stepInto":
    case "debug.stepOut":
    case "debug.toggleBreakpoint":
      return "debug";
    default: {
      const exhaustive: never = id;
      return exhaustive;
    }
  }
}

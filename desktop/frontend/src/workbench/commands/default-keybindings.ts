import type { Keybinding } from "./keymap";

export type CommandId =
  | "workbench.palette.commands"
  | "app.settings"
  | "session.new"
  | "workbench.tab.new"
  | "workbench.tab.close"
  | "workbench.tab.reopenClosed"
  | "workbench.tab.nextRecent"
  | "workbench.tab.previousRecent"
  | "workbench.tab.next"
  | "workbench.tab.previous"
  | "workbench.tab.goTo.1"
  | "workbench.tab.goTo.2"
  | "workbench.tab.goTo.3"
  | "workbench.tab.goTo.4"
  | "workbench.tab.goTo.5"
  | "workbench.tab.goTo.6"
  | "workbench.tab.goTo.7"
  | "workbench.tab.goTo.8"
  | "workbench.tab.goToLast"
  | "workbench.navigate.back"
  | "workbench.navigate.forward"
  | "workbench.view.toggleSidebar"
  | "workbench.view.toggleAuxiliary"
  | "workbench.view.toggleChanges"
  | "workbench.view.togglePanel"
  | "workbench.view.toggleTerminal"
  | "workbench.view.toggleDebugConsole"
  | "workbench.view.focusNextRegion"
  | "workbench.view.focusPreviousRegion"
  | "workbench.mode.agents"
  | "workbench.mode.ide"
  | "ide.quickOpen"
  | "ide.view.explorer"
  | "ide.view.search"
  | "ide.view.scm"
  | "ide.view.debug"
  | "debug.start"
  | "debug.stop"
  | "debug.stepOver"
  | "debug.stepInto"
  | "debug.stepOut"
  | "debug.toggleBreakpoint"
  | "agent.ask"
  | "composer.focus"
  | "composer.pickModel"
  | "settings.search"
  | "sessions.search"
  // Run from menus only; no default key.
  | "workbench.tab.closeOthers"
  | "workbench.tab.closeToRight"
  | "workbench.tab.closeAll"
  | "workbench.tab.pin"
  | "workbench.tab.unpin"
  | "workbench.view.resetLayout";

export const DEFAULT_KEYBINDINGS: readonly (Keybinding & { command: CommandId })[] = [
  { key: "mod+k", command: "workbench.palette.commands", native: true, inTerminal: true },
  { key: "shift+mod+p", command: "workbench.palette.commands" },
  { key: "mod+,", command: "app.settings", native: true, inTerminal: true },
  { key: "mod+n", command: "session.new", when: "hasProject", native: true, inTerminal: true },
  { key: "mod+t", command: "workbench.tab.new", when: "hasProject", native: true, inTerminal: true },
  { key: "mod+w", command: "workbench.tab.close", native: true, inTerminal: true },
  { key: "shift+mod+t", command: "workbench.tab.reopenClosed", when: "hasProject", native: true, inTerminal: true },
  { key: "ctrl+tab", command: "workbench.tab.nextRecent", when: "hasProject" },
  { key: "ctrl+shift+tab", command: "workbench.tab.previousRecent", when: "hasProject" },
  { key: "alt+cmd+right", command: "workbench.tab.next", when: "hasProject && !inputFocus" },
  { key: "alt+cmd+left", command: "workbench.tab.previous", when: "hasProject && !inputFocus" },
  { key: "mod+1", command: "workbench.tab.goTo.1", when: "hasProject" },
  { key: "mod+2", command: "workbench.tab.goTo.2", when: "hasProject" },
  { key: "mod+3", command: "workbench.tab.goTo.3", when: "hasProject" },
  { key: "mod+4", command: "workbench.tab.goTo.4", when: "hasProject" },
  { key: "mod+5", command: "workbench.tab.goTo.5", when: "hasProject" },
  { key: "mod+6", command: "workbench.tab.goTo.6", when: "hasProject" },
  { key: "mod+7", command: "workbench.tab.goTo.7", when: "hasProject" },
  { key: "mod+8", command: "workbench.tab.goTo.8", when: "hasProject" },
  { key: "mod+9", command: "workbench.tab.goToLast", when: "hasProject" },
  { key: "mod+[", command: "workbench.navigate.back", when: "hasProject" },
  { key: "mod+]", command: "workbench.navigate.forward", when: "hasProject" },
  { key: "mod+b", command: "workbench.view.toggleSidebar", native: true, inTerminal: true },
  { key: "mod+i", command: "workbench.view.toggleAuxiliary", when: "inspectorAvailable" },
  // VS Code's "Toggle Secondary Side Bar": the right-hand column, the IDE's Agent panel.
  { key: "alt+mod+b", command: "workbench.view.toggleAuxiliary", when: "inspectorAvailable", inTerminal: true },
  { key: "mod+d", command: "workbench.view.toggleChanges", when: "changesAvailable" },
  { key: "mod+j", command: "workbench.view.togglePanel", when: "hasProject", native: true, inTerminal: true },
  // VS Code's Toggle Terminal and Toggle Debug Console (module-4-debug DESIGN §3.12): each closes the
  // panel when its view is the one showing, else shows it. ⌘J keeps the panel on its last view.
  { key: "ctrl+`", command: "workbench.view.toggleTerminal", when: "hasProject", inTerminal: true },
  { key: "shift+mod+y", command: "workbench.view.toggleDebugConsole", when: "hasProject", inTerminal: true },
  // The two workspaces (DESIGN_DECISIONS.md LC-D05: ⌘E already means "use selection for find").
  { key: "ctrl+cmd+1", command: "workbench.mode.agents", when: "hasProject", native: true, inTerminal: true },
  { key: "ctrl+cmd+2", command: "workbench.mode.ide", when: "hasProject", native: true, inTerminal: true },
  // VS Code's keys for the IDE's views and quick open; each brings the IDE to the front.
  { key: "mod+p", command: "ide.quickOpen", when: "hasProject", native: true, inTerminal: true },
  { key: "shift+mod+e", command: "ide.view.explorer", when: "hasProject" },
  { key: "shift+mod+f", command: "ide.view.search", when: "hasProject" },
  { key: "ctrl+shift+g", command: "ide.view.scm", when: "hasProject" },
  { key: "shift+mod+d", command: "ide.view.debug", when: "hasProject" },
  // Ask Agent (module-3-ide/DESIGN.md §3.5): the Agent panel's composer in the IDE, the thread's in Agents.
  { key: "mod+l", command: "agent.ask", when: "hasProject", inTerminal: true },
  // The composer in front (CP-F06): the Agent panel's in the IDE, the conversation's in Agents. One
  // binding each, so a composer kept mounted behind the other workspace never answers. Not from the code
  // editor: ⌘/ is its Toggle Line Comment.
  { key: "mod+/", command: "composer.focus", when: "hasProject && !codeFocus" },
  { key: "shift+mod+m", command: "composer.pickModel", when: "hasProject && !codeFocus" },
  // Find in Settings (module-1-shell DESIGN §7.7): only while a Settings view is on screen, where no
  // editor or terminal has the key.
  { key: "mod+f", command: "settings.search", when: "settingsVisible" },
  // Find in All Sessions (module-2-agents DESIGN §10): the same rule, while that page is in front.
  { key: "mod+f", command: "sessions.search", when: "sessionsVisible" },
  // VS Code's Focus Next / Previous Part (module-1-shell DESIGN §8.3). In a terminal too: leaving the
  // terminal without the pointer is what it is most often for.
  { key: "f6", command: "workbench.view.focusNextRegion", inTerminal: true },
  { key: "shift+f6", command: "workbench.view.focusPreviousRegion", inTerminal: true },
  // Program debugging (module-4-debug DESIGN §3.11): VS Code's keys, only while the IDE is in front. In
  // a terminal too, as VS Code skips the shell for them. No key for Pause: F6 is the region cycle.
  // F9 is the code editor's own (VS Code's editorTextFocus): the cursor line is its line.
  { key: "f5", command: "debug.start", when: "hasProject && ideFront", inTerminal: true },
  { key: "shift+f5", command: "debug.stop", when: "hasProject && ideFront", inTerminal: true },
  { key: "f10", command: "debug.stepOver", when: "hasProject && ideFront", inTerminal: true },
  { key: "f11", command: "debug.stepInto", when: "hasProject && ideFront", inTerminal: true },
  { key: "shift+f11", command: "debug.stepOut", when: "hasProject && ideFront", inTerminal: true },
  { key: "f9", command: "debug.toggleBreakpoint", when: "hasProject && ideFront && codeFocus" },
];

export function keysFor(command: CommandId, bindings: readonly Keybinding[] = DEFAULT_KEYBINDINGS): string[] {
  return bindings.filter((binding) => binding.command === command).map((binding) => binding.key);
}

import { createRef } from "react";
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { copy } from "../lib/i18n/app-copy";
import type { ShellActions } from "../components/app-shell/AppShell";
import { bridge } from "../lib/bridge";
import { initialState } from "../workbench/store/reducer";
import { workbench } from "../workbench/store/store";
import { useWorkspaceCommands } from "./useWorkspaceCommands";
import { keysFor } from "../workbench/commands/default-keybindings";
import type { IdeController } from "./hooks/useIdeController";
import type { IdeDebug } from "../components/ide/debug/useIdeDebug";
import type { PanelDock } from "./hooks/usePanelDock";

const t = copy.en;

const retired =
  'Error: invalid configuration: /home/lumencortex.json: subagentModel is retired: set "agents": {"explore": {"models": [{"model": "<ref>"}]}, "worker": {"models": [{"model": "<ref>"}]}} instead';

afterEach(() => {
  workbench.load("");
});

function setup(error: string, workbenchState = initialState(), shellActions?: ShellActions, workspace = "/repo", settingsOpen = false) {
  const ide = { showView: vi.fn(), openQuickOpen: vi.fn(), quickOpen: { open: false, recent: [], onOpen: vi.fn(), onClose: vi.fn() } };
  const debug = { start: vi.fn(() => true), askStop: vi.fn(() => true), step: vi.fn(() => true), toggleBreakpointAt: vi.fn() };
  const panel = { toggleTerminal: vi.fn(), toggleConsole: vi.fn() };
  const onNewTask = vi.fn();
  const onNewPanelConversation = vi.fn();
  const onAskAgent = vi.fn(() => true);
  const onFocusComposer = vi.fn(() => true);
  const onPickModel = vi.fn(() => true);
  const onSetRoute = vi.fn();
  const onSettingsChange = vi.fn();
  const shell = createRef<ShellActions | null>() as { current: ShellActions | null };
  shell.current = shellActions ?? null;
  const onMigrateSubagentModel = vi.fn();
  const onOpenWorkspace = vi.fn();
  const onPickWorkspace = vi.fn();
  const onClearError = vi.fn();
  const onPaletteOpenChange = vi.fn();
  const { result } = renderHook(() => useWorkspaceCommands({
    route: { kind: "new-task" },
    selectedSessionId: "",
    ide: ide as unknown as IdeController,
    debug: debug as unknown as IdeDebug,
    panel: panel as unknown as PanelDock,
    workbenchState,
    sessions: [],
    shell,
    workspace,
    locale: "en",
    labels: t,
    settings: { open: settingsOpen, pane: "general", mounted: settingsOpen },
    paletteOpen: false,
    onSetRoute,
    onSettingsChange,
    onPaletteOpenChange,
    onNewTask,
    onNewPanelConversation,
    onAskAgent,
    onFocusComposer,
    onPickModel,
    onPickWorkspace,
    onLocaleChange: vi.fn(),
    onThemePreferenceChange: vi.fn(),
    error,
    onClearError,
    onOpenWorkspace,
    onMigrateSubagentModel,
    onInspectorTabChange: vi.fn(),
    onInspectorOpenChange: vi.fn(),
  }));
  return { result, onSetRoute, onMigrateSubagentModel, onOpenWorkspace, onPickWorkspace, onClearError, shell, onPaletteOpenChange, onSettingsChange, ide, debug, panel, onNewTask, onNewPanelConversation, onAskAgent, onFocusComposer, onPickModel };
}

describe("the subagentModel migration prompt", () => {
  it("offers the one-click migration and calls the bridge repair", () => {
    const { result, onMigrateSubagentModel, onOpenWorkspace, onClearError } = setup(retired);
    expect(result.current.recovery?.label).toBe(t.subagentModelMigrate);
    result.current.recovery?.run();
    expect(onClearError).toHaveBeenCalledTimes(1);
    expect(onMigrateSubagentModel).toHaveBeenCalledTimes(1);
    // Migrating is not a workspace reopen.
    expect(onOpenWorkspace).not.toHaveBeenCalled();
  });

  it("offers no migrate action for any other configuration error", () => {
    const { result } = setup("Error: invalid configuration: /home/lumencortex.json: model \"a/b\" is not defined");
    expect(result.current.recovery?.label).toBe(t.providerConfig);
  });
});

describe("rail navigation", () => {
  it("focuses the most recently used tab that shows the page", () => {
    workbench.load("commands-test");
    workbench.dispatch({ type: "open", ref: { kind: "page", key: "context" } });
    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s1" } });
    workbench.dispatch({ type: "open", ref: { kind: "page", key: "context" } });
    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s2" } });
    const contextId = workbench.getState().agents.tabs.find((tab) => tab.ref.key === "context")!.id;
    const { result, onSetRoute } = setup("", workbench.getState());
    // Session tabs are more recent in mru, but they do not show the context page, so the context tab wins.
    act(() => result.current.navigate("context"));
    expect(workbench.getState().agents.activeTabId).toBe(contextId);
    expect(onSetRoute).not.toHaveBeenCalled();
  });

  it("opens the page's default route when no tab shows it", () => {
    workbench.load("commands-default-route");
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => result.current.navigate("scm"));
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "scm", checkout: "main" });
    act(() => result.current.navigate("context"));
    expect(onSetRoute).toHaveBeenLastCalledWith({ kind: "context" });
  });
});

// Run and Debug's Agents part (module-4-debug DESIGN §3.13): a held Agent opens on its conversation's
// timeline in Agents. The route is the whole effect: the mode switch is the store's, and nothing is
// sent to Core (module-1-shell: a switch stops no run, restarts no runtime, re-reads no model).
describe("opening a held Agent's timeline", () => {
  it("brings Agents forward on the conversation's timeline and keeps both workspaces as they were", () => {
    workbench.load("commands-open-timeline");
    openTabs("a");
    workbench.dispatch({ type: "ideOpen", ref: { kind: "file", key: "src/a.ts" } });
    workbench.dispatch({ type: "setMode", mode: "ide" });
    const before = workbench.getState();
    const { result, onSetRoute } = setup("", before);
    act(() => result.current.openTimeline("root-a"));
    const after = workbench.getState();
    expect(after.mode).toBe("agents");
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "thread", sessionId: "root-a", view: "timeline" });
    // A switch stops no run and loses nothing: the tabs and editors are the same objects.
    expect(after.agents.tabs).toBe(before.agents.tabs);
    expect(after.ide.groups).toBe(before.ide.groups);
  });

  it("opens a conversation the session list does not have yet; the route decides, not the list", () => {
    workbench.load("commands-open-timeline-unknown");
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => result.current.openTimeline("session_not_listed"));
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "thread", sessionId: "session_not_listed", view: "timeline" });
    expect(workbench.getState().mode).toBe("agents");
  });
});

// Program debugging's keys (module-4-debug DESIGN §3.11) are VS Code's, and only while the IDE is in
// front: in Agents, F5 or F10 is left to whatever has the focus.
describe("the debug keys", () => {
  const press = (key: string, shiftKey = false) => {
    const event = new KeyboardEvent("keydown", { key, code: key, shiftKey, bubbles: true, cancelable: true });
    (document.activeElement ?? window).dispatchEvent(event);
    return event;
  };

  it("drive the debugger in the IDE and are left alone in Agents", () => {
    workbench.load("debug-keys");
    const { debug } = setup("", workbench.getState());
    expect(press("F5").defaultPrevented).toBe(false);
    expect(debug.start).not.toHaveBeenCalled();

    act(() => workbench.dispatch({ type: "setMode", mode: "ide" }));
    expect(press("F5").defaultPrevented).toBe(true);
    expect(debug.start).toHaveBeenCalledTimes(1);
    press("F10");
    press("F11");
    press("F11", true);
    expect(debug.step.mock.calls).toEqual([["step_over"], ["step_into"], ["step_out"]]);
    press("F5", true);
    expect(debug.askStop).toHaveBeenCalledTimes(1);
  });

  // The positive case needs the real code editor's cursor: the browser suite and the packaged probe have it.
  it("F9 is the code editor's: with the keyboard in a field it is left alone", () => {
    workbench.load("debug-f9");
    workbench.dispatch({ type: "ideOpen", ref: { kind: "file", key: "src/main.c" } });
    workbench.dispatch({ type: "setMode", mode: "ide" });
    const { debug } = setup("", workbench.getState());
    // Focus outside any code editor (a composer, a field): the key is not taken.
    const field = document.createElement("textarea");
    document.body.append(field);
    field.focus();
    expect(press("F9").defaultPrevented).toBe(false);
    expect(debug.toggleBreakpointAt).not.toHaveBeenCalled();
    field.remove();
  });
});

// ⌘F is Settings search only while a Settings view is on screen (module-1-shell DESIGN §7.7); anywhere
// else the key is left to whatever has the focus.
describe("⌘F in Settings", () => {
  const press = () => {
    const event = new KeyboardEvent("keydown", { key: "f", code: "KeyF", metaKey: true, bubbles: true, cancelable: true });
    window.dispatchEvent(event);
    return event;
  };
  const searchField = (host: HTMLElement) => {
    const input = document.createElement("input");
    input.className = "settings-search-input";
    input.value = "theme";
    host.append(input);
    return input;
  };

  it("focuses the search field of the Settings tab in front and selects its query", () => {
    workbench.load("settings-search-key");
    workbench.dispatch({ type: "open", ref: { kind: "settings", key: "" }, position: { view: "general" } });
    setup("", workbench.getState());
    const field = searchField(document.body);
    try {
      expect(press().defaultPrevented).toBe(true);
      expect(document.activeElement).toBe(field);
      expect([field.selectionStart, field.selectionEnd]).toEqual([0, field.value.length]);
    } finally {
      field.remove();
    }
  });

  it("leaves the key alone while a thread is in front", () => {
    workbench.load("settings-search-thread");
    workbench.dispatch({ type: "open", ref: { kind: "settings", key: "" }, position: { view: "general" } });
    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s1" } });
    setup("", workbench.getState());
    const field = searchField(document.body);
    try {
      expect(press().defaultPrevented).toBe(false);
      expect(document.activeElement).not.toBe(field);
    } finally {
      field.remove();
    }
  });

  it("works in the welcome screen's Settings sheet, unless another dialog is over it", () => {
    setup("", initialState(), undefined, "", true);
    const sheet = document.createElement("div");
    sheet.className = "modal settings-sheet";
    sheet.setAttribute("role", "dialog");
    sheet.setAttribute("aria-modal", "true");
    document.body.append(sheet);
    const field = searchField(sheet);
    const confirm = document.createElement("div");
    confirm.setAttribute("role", "dialog");
    confirm.setAttribute("aria-modal", "true");
    try {
      expect(press().defaultPrevented).toBe(true);
      expect(document.activeElement).toBe(field);

      field.blur();
      document.body.append(confirm);
      expect(press().defaultPrevented).toBe(false);
      expect(document.activeElement).not.toBe(field);
    } finally {
      confirm.remove();
      sheet.remove();
    }
  });
});

function openTabs(...keys: string[]) {
  for (const key of keys) workbench.dispatch({ type: "open", ref: { kind: "thread", key } });
}

function tabIdOf(key: string) {
  return workbench.getState().agents.tabs.find((tab) => tab.ref.key === key)!.id;
}

describe("the keymap's commands", () => {
  it("palette and Settings run even while a modal layer is open", () => {
    const { result, onPaletteOpenChange, ide } = setup("");
    const dialog = document.createElement("div");
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    document.body.append(dialog);
    try {
      // The modal can be Go to File itself: ⌘K turns it into the command palette (DESIGN §8.2).
      expect(result.current.run("workbench.palette.commands")).toBe(true);
      expect(onPaletteOpenChange).toHaveBeenCalledWith(true);
      expect(ide.quickOpen.onClose).toHaveBeenCalledTimes(1);
      expect(result.current.run("workbench.tab.close")).toBe(false);
    } finally {
      dialog.remove();
    }
  });

  it("⌘W on the permanent tab hides the window and closes nothing", () => {
    const hide = vi.spyOn(bridge, "hideWindow").mockResolvedValue(undefined);
    const { result } = setup("");
    expect(result.current.run("workbench.tab.close")).toBe(true);
    expect(hide).toHaveBeenCalledTimes(1);
    expect(workbench.getState().agents.tabs).toHaveLength(1);
    hide.mockRestore();
  });

  it("⌘W closes the active thread tab", () => {
    workbench.load("commands-close");
    openTabs("a", "b");
    const { result } = setup("", workbench.getState());
    expect(result.current.run("workbench.tab.close")).toBe(true);
    expect(workbench.getState().agents.tabs.map((tab) => tab.ref.key)).toEqual(["", "a"]);
  });

  // Host baseline fixture TAB-01 (docs/desktop-2.0/host-integration/BASELINE.md): a tab is a view.
  // Closing the tab of a running conversation, closing the others, and switching mode call nothing in
  // Core - no Stop, no delete, no LSP/MCP/kernel/terminal teardown - so the run keeps going and the
  // conversation reopens where it was. Stopping is the conversation's own Stop (CancelSubtree).
  it("closing and switching tabs sends nothing to Core", () => {
    workbench.load("commands-close-lifecycle");
    openTabs("a", "b", "c");
    const { result } = setup("", workbench.getState());
    // Spied after mount: mounting sets the native menu's language (a Desktop call, not Core's).
    // Widened to a plain method table: spying the bridge's full union of keys exceeds TS's instantiation depth.
    const methods: Record<string, (...args: never[]) => unknown> = bridge;
    const calls = Object.keys(methods).map((name) => vi.spyOn(methods, name));
    try {
      expect(result.current.run("workbench.tab.close")).toBe(true);
      act(() => workbench.dispatch({ type: "activate", tabId: tabIdOf("a") }));
      expect(result.current.run("workbench.tab.closeOthers")).toBe(true);
      expect(result.current.run("workbench.mode.ide")).toBe(true);
      expect(workbench.getState().mode).toBe("ide");
      expect(result.current.run("workbench.mode.agents")).toBe(true);
      expect(workbench.getState().agents.tabs.map((tab) => tab.ref.key)).toEqual(["", "a"]);
      for (const call of calls) expect(call).not.toHaveBeenCalled();
    } finally {
      for (const call of calls) call.mockRestore();
    }
  });

  it("reopen restores the closed tab, and reports false when nothing comes back", () => {
    workbench.load("commands-reopen");
    openTabs("a");
    workbench.dispatch({ type: "close", tabId: tabIdOf("a") });
    const { result, shell } = setup("", workbench.getState());
    expect(shell.current).toBeNull();
    expect(result.current.run("workbench.tab.reopenClosed")).toBe(true);
    expect(workbench.getState().agents.tabs.map((tab) => tab.ref.key)).toEqual(["", "a"]);
    expect(result.current.run("workbench.tab.reopenClosed")).toBe(false);
  });

  it("goTo returns false for a tab that does not exist", () => {
    workbench.load("commands-goto");
    openTabs("a");
    const { result } = setup("", workbench.getState());
    expect(result.current.run("workbench.tab.goTo.3")).toBe(false);
    expect(result.current.run("workbench.tab.goTo.2")).toBe(true);
    expect(workbench.getState().agents.activeTabId).toBe(tabIdOf("a"));
  });

  it("next and previous need two tabs and wrap around", () => {
    workbench.load("commands-step");
    const { result } = setup("", workbench.getState());
    expect(result.current.run("workbench.tab.next")).toBe(false);
    openTabs("a", "b");
    // Active is b, the last tab: next wraps to home, and previous from home wraps back through b to a.
    expect(result.current.run("workbench.tab.next")).toBe(true);
    expect(workbench.getState().agents.activeTabId).toBe("t1");
    expect(result.current.run("workbench.tab.previous")).toBe(true);
    expect(result.current.run("workbench.tab.previous")).toBe(true);
    expect(workbench.getState().agents.activeTabId).toBe(tabIdOf("a"));
  });

  it("the view commands need a shell, and toggleAuxiliary needs an inspector", () => {
    const toggleSidebar = vi.fn();
    const toggleInspector = vi.fn();
    const toggleBottom = vi.fn();
    const resetLayout = vi.fn();
    const { result, shell } = setup("", initialState(), { toggleSidebar, toggleInspector, revealInspector: vi.fn(), hideInspector: vi.fn(), toggleBottom, resetLayout, inspectorAvailable: false });
    expect(shell.current).not.toBeNull();
    expect(result.current.run("workbench.view.toggleSidebar")).toBe(true);
    expect(toggleSidebar).toHaveBeenCalledTimes(1);
    expect(result.current.run("workbench.view.togglePanel")).toBe(true);
    expect(toggleBottom).toHaveBeenCalledTimes(1);
    expect(result.current.run("workbench.view.toggleAuxiliary")).toBe(false);
    expect(toggleInspector).not.toHaveBeenCalled();
    expect(result.current.run("workbench.view.resetLayout")).toBe(true);
    expect(resetLayout).toHaveBeenCalledTimes(1);
  });

  it("the view commands report false with no shell mounted", () => {
    const { result } = setup("");
    expect(result.current.run("workbench.view.toggleSidebar")).toBe(false);
    expect(result.current.run("workbench.view.togglePanel")).toBe(false);
    expect(result.current.run("workbench.view.resetLayout")).toBe(false);
  });

  // ⌃` and ⇧⌘Y (module-4-debug DESIGN §3.12): the panel's own views, chosen from either workspace.
  it("⌃` toggles the terminal where it is; ⇧⌘Y brings the IDE forward on the Debug Console", () => {
    workbench.load("panel-keys");
    const { panel } = setup("", workbench.getState());
    const press = (init: KeyboardEventInit) => {
      const event = new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
      window.dispatchEvent(event);
      return event;
    };
    expect(press({ key: "`", code: "Backquote", ctrlKey: true }).defaultPrevented).toBe(true);
    expect(panel.toggleTerminal).toHaveBeenCalledTimes(1);
    expect(workbench.getState().mode).toBe("agents");

    expect(press({ key: "Y", code: "KeyY", metaKey: true, shiftKey: true }).defaultPrevented).toBe(true);
    expect(panel.toggleConsole).toHaveBeenCalledTimes(1);
    expect(workbench.getState().mode).toBe("ide");
  });

  it("the panel's views need a project", () => {
    const { result, panel } = setup("", initialState(), undefined, "");
    expect(result.current.run("workbench.view.toggleTerminal")).toBe(false);
    expect(result.current.run("workbench.view.toggleDebugConsole")).toBe(false);
    expect(panel.toggleTerminal).not.toHaveBeenCalled();
    expect(panel.toggleConsole).not.toHaveBeenCalled();
  });

  it("⌘W during a modal layer does not close a tab", () => {
    workbench.load("commands-overlay");
    openTabs("a");
    const dialog = document.createElement("div");
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    document.body.append(dialog);
    try {
      const { result } = setup("", workbench.getState());
      expect(result.current.run("workbench.tab.close")).toBe(false);
      expect(workbench.getState().agents.tabs).toHaveLength(2);
    } finally {
      dialog.remove();
    }
  });

  it("menu commands run the mapped command", () => {
    workbench.load("commands-menu");
    openTabs("a");
    const { result, onSetRoute } = setup("", workbench.getState());
    expect(result.current.run("workbench.tab.close")).toBe(true);
    expect(onSetRoute).not.toHaveBeenCalled();
    expect(workbench.getState().agents.tabs.map((tab) => tab.ref.key)).toEqual([""]);
  });
});

describe("opening Settings", () => {
  const settingsTab = () => workbench.getState().agents.tabs.find((tab) => tab.ref.kind === "settings");

  it("with a project, no pane focuses an existing settings tab without navigating", () => {
    workbench.load("settings-focus");
    workbench.dispatch({ type: "open", ref: { kind: "settings", key: "" }, position: { view: "models" } });
    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s1" } });
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => result.current.openSettings());
    expect(onSetRoute).not.toHaveBeenCalled();
    expect(workbench.getState().agents.activeTabId).toBe(settingsTab()!.id);
  });

  it("with a project and no existing tab, no pane opens the tab on General", () => {
    workbench.load("settings-open");
    const { result, onSetRoute, onSettingsChange } = setup("", workbench.getState());
    act(() => result.current.openSettings());
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "settings", pane: "general" });
    expect(onSettingsChange).not.toHaveBeenCalled();
  });

  it("with a project, a pane navigates the settings tab to that pane", () => {
    workbench.load("settings-pane");
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => result.current.openSettings("models"));
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "settings", pane: "models" });
  });

  // M1S3-IR-O10: ⌘, (app.settings, also the native menu) and the palette's "Settings" bring an open
  // Settings tab forward on the pane it was on; only an entry that names a pane switches panes.
  it("⌘, and the palette's Settings bring an open settings tab forward on its current pane", () => {
    workbench.load("settings-keep-pane");
    workbench.dispatch({ type: "open", ref: { kind: "settings", key: "" }, position: { view: "permissions" } });
    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s1" } });
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => { result.current.run("app.settings"); });
    expect(onSetRoute).not.toHaveBeenCalled();
    expect(workbench.getState().agents.activeTabId).toBe(settingsTab()!.id);

    workbench.dispatch({ type: "open", ref: { kind: "session", key: "s1" } });
    act(() => result.current.paletteActions.find((item) => item.id === "settings")!.run());
    expect(onSetRoute).not.toHaveBeenCalled();
    expect(workbench.getState().agents.activeTabId).toBe(settingsTab()!.id);
    expect(settingsTab()!.history[settingsTab()!.cursor]).toEqual({ view: "permissions" });

    act(() => result.current.paletteActions.find((item) => item.id === "models")!.run());
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "settings", pane: "models" });
  });

  it("⌘, with no settings tab yet opens one on General", () => {
    workbench.load("settings-first-open");
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => { result.current.run("app.settings"); });
    expect(onSetRoute).toHaveBeenCalledWith({ kind: "settings", pane: "general" });
  });

  it("⌘, in the IDE brings the settings editor forward on its current pane", () => {
    workbench.load("settings-ide");
    workbench.dispatch({ type: "setMode", mode: "ide" });
    workbench.dispatch({ type: "ideOpen", ref: { kind: "settings", key: "" }, position: { view: "shortcuts" } });
    workbench.dispatch({ type: "ideOpen", ref: { kind: "file", key: "src/a.ts" } });
    const { result } = setup("", workbench.getState());
    act(() => { result.current.run("app.settings"); });
    const group = workbench.getState().ide.groups[0];
    const active = group.editors.find((editor) => editor.id === group.activeEditorId)!;
    expect(active.ref.kind).toBe("settings");
    expect(active.position).toEqual({ view: "shortcuts" });
  });

  it("without a project the sheet opens on the given pane, as before", () => {
    const { result, onSetRoute, onSettingsChange } = setup("", initialState(), undefined, "");
    act(() => result.current.openSettings("models"));
    expect(onSettingsChange).toHaveBeenCalledWith({ open: true, pane: "models", mounted: true });
    expect(onSetRoute).not.toHaveBeenCalled();
  });
});

describe("while the IDE is in front", () => {
  const file = (key: string) => ({ kind: "file", key });
  const ideKeys = () => workbench.getState().ide.groups[0].editors.map((editor) => editor.ref.key);

  function ideWith(project: string, ...files: string[]) {
    workbench.load(project);
    openTabs("a");
    for (const key of files) workbench.dispatch({ type: "ideOpen", ref: file(key) });
    workbench.dispatch({ type: "setMode", mode: "ide" });
  }

  it("⌘W closes the active editor and leaves the Agents tabs alone; ⇧⌘T brings it back", () => {
    ideWith("ide-close", "src/a.ts", "src/b.ts");
    const { result } = setup("", workbench.getState());
    expect(result.current.run("workbench.tab.close")).toBe(true);
    expect(ideKeys()).toEqual(["src/a.ts"]);
    expect(workbench.getState().agents.tabs.map((tab) => tab.ref.key)).toEqual(["", "a"]);
    expect(result.current.run("workbench.tab.reopenClosed")).toBe(true);
    expect(ideKeys()).toEqual(["src/a.ts", "src/b.ts"]);
    expect(result.current.run("workbench.tab.reopenClosed")).toBe(false);
  });

  it("⌘W with no editor open hides the window", () => {
    const hide = vi.spyOn(bridge, "hideWindow").mockResolvedValue(undefined);
    ideWith("ide-empty");
    const { result } = setup("", workbench.getState());
    expect(result.current.run("workbench.tab.close")).toBe(true);
    expect(hide).toHaveBeenCalledTimes(1);
    expect(workbench.getState().agents.tabs).toHaveLength(2);
    hide.mockRestore();
  });

  it("history and Agents-only tab keys are not handled, so they reach the focused control", () => {
    ideWith("ide-pass", "src/a.ts");
    const before = workbench.getState();
    const { result } = setup("", before);
    for (const command of ["workbench.navigate.back", "workbench.tab.goToLast", "workbench.tab.goTo.2"] as const) {
      expect(result.current.run(command)).toBe(false);
    }
    expect(workbench.getState()).toBe(before);
  });

  it("a new conversation opens in the Agent panel and the IDE stays in front (module-3-ide §3.4)", () => {
    ideWith("ide-new");
    const shellActions = { toggleSidebar: vi.fn(), toggleInspector: vi.fn(), revealInspector: vi.fn(), hideInspector: vi.fn(), toggleBottom: vi.fn(), resetLayout: vi.fn(), inspectorAvailable: true };
    const { result, onNewTask, onNewPanelConversation } = setup("", workbench.getState(), shellActions);
    for (const command of ["session.new", "workbench.tab.new"] as const) {
      expect(result.current.run(command)).toBe(true);
    }
    expect(onNewPanelConversation).toHaveBeenCalledTimes(2);
    expect(shellActions.revealInspector).toHaveBeenCalledTimes(2);
    expect(onNewTask).not.toHaveBeenCalled();
    expect(workbench.getState().mode).toBe("ide");
  });

  it("Ask Agent shows the panel in the IDE and only focuses the composer in Agents", () => {
    ideWith("ide-ask");
    const shellActions = { toggleSidebar: vi.fn(), toggleInspector: vi.fn(), revealInspector: vi.fn(), hideInspector: vi.fn(), toggleBottom: vi.fn(), resetLayout: vi.fn(), inspectorAvailable: true };
    const { result, onAskAgent } = setup("", workbench.getState(), shellActions);
    expect(result.current.run("agent.ask")).toBe(true);
    expect(shellActions.revealInspector).toHaveBeenCalledTimes(1);
    workbench.dispatch({ type: "setMode", mode: "agents" });
    expect(result.current.run("agent.ask")).toBe(true);
    expect(shellActions.revealInspector).toHaveBeenCalledTimes(1);
    expect(onAskAgent).toHaveBeenCalledTimes(2);
    expect(setup("", initialState(), shellActions, "").result.current.run("agent.ask")).toBe(false);
  });

  // CP-F06: one keymap binding each, so the composer kept mounted behind the other workspace never answers.
  it("routes ⌘/ and ⌘⇧M to the composer in front through the keymap, showing the Agent panel in the IDE", () => {
    ideWith("ide-composer");
    const shellActions = { toggleSidebar: vi.fn(), toggleInspector: vi.fn(), revealInspector: vi.fn(), hideInspector: vi.fn(), toggleBottom: vi.fn(), resetLayout: vi.fn(), inspectorAvailable: true };
    const { result, onFocusComposer, onPickModel } = setup("", workbench.getState(), shellActions);
    expect(result.current.run("composer.focus")).toBe(true);
    expect(result.current.run("composer.pickModel")).toBe(true);
    expect(shellActions.revealInspector).toHaveBeenCalledTimes(2);
    workbench.dispatch({ type: "setMode", mode: "agents" });
    expect(result.current.run("composer.focus")).toBe(true);
    expect(shellActions.revealInspector).toHaveBeenCalledTimes(2);
    expect([onFocusComposer.mock.calls.length, onPickModel.mock.calls.length]).toEqual([2, 1]);
    expect(setup("", initialState(), shellActions, "").result.current.run("composer.focus")).toBe(false);
    expect(keysFor("composer.focus")).toEqual(["mod+/"]);
    expect(keysFor("composer.pickModel")).toEqual(["shift+mod+m"]);
  });

  it("Settings opens as an editor in the active group, not as an Agents tab", () => {
    ideWith("ide-settings", "src/a.ts");
    const { result, onSetRoute } = setup("", workbench.getState());
    act(() => result.current.openSettings("models"));
    expect(onSetRoute).not.toHaveBeenCalled();
    const editor = workbench.getState().ide.groups[0].editors.find((candidate) => candidate.ref.kind === "settings");
    expect(editor?.position).toEqual({ view: "models" });
    expect(workbench.getState().agents.tabs.some((tab) => tab.ref.kind === "settings")).toBe(false);
  });

  it("the view keys need a project and reach the IDE's views", () => {
    const { result, ide } = setup("", initialState(), undefined, "");
    expect(result.current.run("ide.view.search")).toBe(false);
    const withProject = setup("");
    expect(withProject.result.current.run("ide.view.search")).toBe(true);
    expect(withProject.ide.showView).toHaveBeenCalledWith("search");
    expect(withProject.result.current.run("ide.quickOpen")).toBe(true);
    expect(withProject.ide.openQuickOpen).toHaveBeenCalledTimes(1);
    expect(ide.showView).not.toHaveBeenCalled();
  });
});

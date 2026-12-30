import { createElement, useEffect, useMemo, useRef, type MutableRefObject } from "react";
import { flushSync } from "react-dom";
import type { PaletteAction } from "../components/app-shell/CommandPalette";
import type { ShellActions } from "../components/app-shell/AppShell";
import { Icon } from "../components/primitives/Icon";
import type { IconName } from "../components/primitives/icons";
import type { SettingsPane } from "../components/settings/SettingsSheet";
import { focusSettingsSearch } from "../components/settings/SettingsSearch";
import { focusSessionsSearch } from "../components/sessions/SessionsPageBar";
import { copy, type AppCopy, type Locale } from "../lib/i18n/app-copy";
import { fill } from "../lib/i18n/fill";
import { normalizeQuery } from "../lib/search-text";
import type { ThemePreference } from "../lib/theme";
import type { Session } from "../types";
import type { InspectorTab } from "../components/inspector/inspector-types";
import type { Auxiliary } from "./inspector-specs";
import { installNativeMenu, menuCommandId } from "../lib/native-menu";
import { bridge, onMenuCommand } from "../lib/bridge";
import { useExecutionEnabled } from "../lib/execution-capability";
import { errorRecoveryKind } from "./error-recovery";
import { focusRegion, trackRegionFocus } from "./focus-regions";
import { workbench } from "../workbench/store/store";
import { activeTab, canGoBack, canGoForward } from "../workbench/store/reducer";
import { activeEditor } from "../workbench/store/ide-reducer";
import type { IdeView, WorkbenchAction, WorkbenchState } from "../workbench/store/types";
import { ideTabCommand, type IdeCommandEffect } from "../workbench/ide/ide-commands";
import { SETTINGS_REF } from "../workbench/ide/resources";
import { focusEditorGroup } from "../components/ide/EditorArea";
import { cursorLineIn } from "../components/ide/code/CodeView";
import type { IdeDebug } from "../components/ide/debug/useIdeDebug";
import type { IdeController } from "./hooks/useIdeController";
import type { PanelDock } from "./hooks/usePanelDock";
import { keysFor, type CommandId } from "../workbench/commands/default-keybindings";
import { chordLabel } from "../workbench/commands/keymap";
import { agentsPage, IDE_VIEWS } from "../workbench/contributions/views";
import { keyContext, modalOpen, useKeybindings } from "./hooks/useKeybindings";
import { reopenValid } from "./hooks/useWorkbenchRoute";
import type { SessionsFolder } from "../components/sessions/sessions-model";
import { isExternal } from "./hooks/useHarness";
import { routePage, shownThreadView, showsConversation, threadRoute, type ThreadView, type WorkspacePage, type WorkspaceRoute } from "./workspace-route";
import { tabRoute } from "./route-tabs";

/** Settings sheet state: `mounted` stays true after the first open so unsaved edits survive. */
export type SettingsState = { open: boolean; pane: SettingsPane; mounted: boolean };

type Input = {
  route: WorkspaceRoute;
  current?: Session;
  selectedSessionId: string;
  /** The IDE workspace's actions: its views, Go to File. */
  ide: IdeController;
  /** The IDE's program debugging: F5, F9, F10, F11 and their shifted keys drive it. */
  debug: IdeDebug;
  /** The bottom panel's views: ⌃` and ⇧⌘Y choose the terminal or the Debug Console. */
  panel: PanelDock;
  workbenchState: WorkbenchState;
  sessions: Session[];
  /** The window shell's actions (sidebar, inspector, bottom panel), set by AppShell while mounted. */
  shell: MutableRefObject<ShellActions | null>;
  workspace: string;
  workspaceGeneration?: number;
  locale: Locale;
  labels: AppCopy;
  settings: SettingsState;
  paletteOpen: boolean;
  onSetRoute: (route: WorkspaceRoute) => void;
  onSettingsChange: (settings: SettingsState) => void;
  onPaletteOpenChange: (open: boolean) => void;
  onNewTask: () => void;
  /** A new conversation in the IDE's Agent panel (module-3-ide/DESIGN.md §3.4); the caller shows the panel. */
  onNewPanelConversation: () => void;
  /** Puts the keyboard in the composer of the workspace in front; false when there is none to take it. */
  onAskAgent: () => boolean;
  /** ⌘/ and ⌘⇧M: the composer in front takes the keyboard, or opens its model menu (CP-F06). */
  onFocusComposer: () => boolean;
  onPickModel: () => boolean;
  onPickWorkspace: () => void;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  error: string;
  onClearError: () => void;
  onOpenWorkspace: (path: string) => void;
  /** The Agents right-hand column. */
  auxiliary: Auxiliary;
  onAuxiliaryChange: (auxiliary: Auxiliary) => void;
  onInspectorTabChange: (tab: InspectorTab) => void;
};

const LOCALES = Object.keys(copy) as Locale[];

/** The palette's session-view commands, in the order of the page bar's segmented control. */
const SESSION_VIEW_COMMANDS: { view: ThreadView; icon: IconName; label: (labels: AppCopy) => string }[] = [
  { view: "conversation", icon: "discussion", label: (l) => l.cmdShowConversation },
  { view: "changes", icon: "changes", label: (l) => l.cmdShowChanges },
  { view: "timeline", icon: "timeline", label: (l) => l.cmdShowTimeline },
  { view: "notebook", icon: "notebook", label: (l) => l.cmdShowNotebook },
];

function pageDefaultRoute(page: WorkspacePage): WorkspaceRoute {
  if (page === "threads") return { kind: "new-task" };
  if (page === "sessions") return { kind: "sessions", folder: "all", layout: "list" };
  if (page === "scm") return { kind: "scm", checkout: "main" };
  return { kind: page };
}

/** A store action that changed nothing reports false, so the key is left alone. */
function dispatchChanged(action: WorkbenchAction): boolean {
  const before = workbench.getState();
  workbench.dispatch(action);
  return workbench.getState() !== before;
}

/**
 * Page navigation, the Settings sheet, the command palette, the keymap's commands and the error toast's
 * recovery action. Keys and menu items reach `run`; the palette reaches `execute`, because it is itself
 * a modal layer that would otherwise block the command it starts.
 */
export function useWorkspaceCommands(input: Input) {
  const { route, current, workspace, labels, settings } = input;
  const executionEnabled = useExecutionEnabled(input.workspaceGeneration);

  // With a project open Settings is a tab in the main pane (an editor when the IDE is in front); the
  // sheet remains on the welcome screen. Without a pane, an open settings tab is only focused (it keeps
  // the pane it was on); with one, the tab navigates to that pane (history +1). Without a project the
  // sheet opens on the given pane.
  const openSettings = (pane?: SettingsPane) => {
    input.onPaletteOpenChange(false);
    if (!input.workspace) {
      input.onSettingsChange({ open: true, pane: pane ?? settings.pane, mounted: true });
      return;
    }
    if (workbench.getState().mode === "ide") {
      workbench.dispatch({ type: "ideOpen", ref: SETTINGS_REF, position: pane ? { view: pane } : undefined });
      return;
    }
    const existing = input.workbenchState.agents.tabs.find((tab) => tab.ref.kind === "settings");
    if (existing && pane === undefined) {
      workbench.dispatch({ type: "activate", tabId: existing.id });
      return;
    }
    input.onSetRoute({ kind: "settings", pane: pane ?? "general" });
  };
  const closeSettings = () => input.onSettingsChange({ ...settings, open: false });

  // A rail page focuses the most recently used tab that shows it, so each page reopens what it last
  // showed (a thread, a checkout); without one, the page's default route opens in a tab. The pages are
  // the Agents workspace's, so reaching one from the IDE brings Agents to the front.
  const navigate = (page: WorkspacePage) => {
    if (settings.open) closeSettings();
    workbench.dispatch({ type: "setMode", mode: "agents" });
    const { mru, tabs } = input.workbenchState.agents;
    for (const id of mru) {
      const tab = tabs.find((item) => item.id === id);
      if (tab && routePage(tabRoute(tab)) === page) {
        workbench.dispatch({ type: "activate", tabId: tab.id });
        return;
      }
    }
    input.onSetRoute(pageDefaultRoute(page));
  };

  // All Sessions on one folder: the tab keeps its layout, and the folder is a step in its history.
  const openSessionsFolder = (folder: SessionsFolder) => {
    navigate("sessions");
    const route = tabRoute(activeTab(workbench.getState().agents));
    if (route.kind === "sessions") input.onSetRoute({ ...route, folder });
  };

  // A thread chosen while the IDE is in front opens in its Agent panel (module-3-ide/DESIGN.md §3.4); in
  // Agents, as a tab.
  const openThread = (sessionId: string) => {
    if (workbench.getState().mode !== "ide") {
      input.onSetRoute({ kind: "thread", sessionId });
      return;
    }
    input.shell.current?.revealInspector();
    workbench.dispatch({ type: "chatOpen", sessionId });
  };
  // Run and Debug's Agents part (module-4-debug DESIGN §3.13): a held Agent opens on its run's timeline in Agents.
  const openTimeline = (sessionId: string) => {
    workbench.dispatch({ type: "setMode", mode: "agents" });
    input.onSetRoute(threadRoute(sessionId, "timeline"));
  };

  const darkNow = typeof document !== "undefined" && document.documentElement.dataset.theme === "dark";
  // An entry is found by its title in either language (module-1-shell DESIGN §8.2), so the title is a
  // function of the copy, not the string the interface shows.
  const action = (id: string, icon: IconName, title: (labels: AppCopy) => string, run: () => void, keys?: string): PaletteAction => ({
    id,
    icon: createElement(Icon, { name: icon, size: 15 }),
    label: title(labels),
    titles: [...new Set(LOCALES.map((locale) => normalizeQuery(title(copy[locale]))))],
    keys,
    run,
  });
  const hint = (command: CommandId) => {
    const chord = keysFor(command)[0];
    return chord ? chordLabel(chord) : undefined;
  };
  const sessionIds = useMemo(() => new Set(input.sessions.map((session) => session.id)), [input.sessions]);
  const active = activeTab(input.workbenchState.agents);
  const { ide: ideState } = input.workbenchState;
  const inIde = input.workbenchState.mode === "ide";
  // The tab entries follow the workspace in front: in the IDE they are about its editors.
  const canCloseTab = inIde ? activeEditor(ideState) !== undefined : active.ref.kind !== "home";
  const canReopenTab = inIde ? ideState.closed.length > 0 : input.workbenchState.agents.closed.length > 0;
  const ideEntry = (title: (labels: AppCopy) => string) => (each: AppCopy) => `${each.modeIde}: ${title(each)}`;
  const paneEntry = (pane: (labels: AppCopy) => string) => (each: AppCopy) => fill(each.settingsPaneEntry, { pane: pane(each) });
  const pageAction = (page: WorkspacePage) => {
    const entry = agentsPage(page);
    return action(`page-${page}`, entry.icon, entry.title, () => navigate(page));
  };
  const shell = input.shell.current;
  const paletteActions: PaletteAction[] = [
    ...(workspace ? [action("new", "newThread", (l) => l.newTask, () => execute("session.new"), hint("session.new"))] : []),
    action("open-project", "projectOpen", (l) => l.openProjectEllipsis, input.onPickWorkspace),
    pageAction("muse"),
    ...(workspace ? [
      inIde
        ? action("mode-agents", "modeAgents", (l) => l.modeAgentsView, () => execute("workbench.mode.agents"), hint("workbench.mode.agents"))
        : action("mode-ide", "modeIde", (l) => l.modeIdeView, () => execute("workbench.mode.ide"), hint("workbench.mode.ide")),
      action("quick-open", "file", (l) => l.ideQuickOpen, () => execute("ide.quickOpen"), hint("ide.quickOpen")),
      pageAction("threads"),
      pageAction("sessions"),
      action("page-sessions-attention", "inbox", (l) => `${agentsPage("sessions").title(l)}: ${l.attentionThreads}`, () => openSessionsFolder("attention")),
      pageAction("context"),
      pageAction("scm"),
      // The agent catalog and the plugins are Settings panes (module-1-shell DESIGN §7.6).
      action("settings-agents", "agents", paneEntry((l) => l.settingsAgents), () => openSettings("agents")),
      action("settings-plugins", "plugin", paneEntry((l) => l.settingsPlugins), () => openSettings("plugins")),
      ...IDE_VIEWS.map((view) => action(`ide-${view.id}`, view.icon, ideEntry(view.title), () => execute(view.command), hint(view.command))),
    ] : []),
    ...(workspace && canCloseTab
      ? [action("close-tab", "close", (l) => l.tabClose, () => execute("workbench.tab.close"), hint("workbench.tab.close"))]
      : []),
    ...(workspace && canReopenTab
      ? [action("reopen-tab", "history", (l) => l.tabReopenClosed, () => execute("workbench.tab.reopenClosed"), hint("workbench.tab.reopenClosed"))]
      : []),
    ...(workspace && !inIde && canGoBack(active)
      ? [action("back", "back", (l) => l.navBack, () => execute("workbench.navigate.back"), hint("workbench.navigate.back"))]
      : []),
    ...(workspace && !inIde && canGoForward(active)
      ? [action("forward", "forward", (l) => l.navForward, () => execute("workbench.navigate.forward"), hint("workbench.navigate.forward"))]
      : []),
    // The session tab's other views (module-2-agents DESIGN §14.1, §15.1); the one in front is not
    // listed, nor the Notebook while Core's execution runtimes are off.
    ...(current && route.kind === "thread"
      ? SESSION_VIEW_COMMANDS.filter(({ view }) => view !== shownThreadView(route, executionEnabled)
        && (!isExternal(current) || (view !== "timeline" && view !== "notebook")) && (view !== "notebook" || executionEnabled)).map(({ view, icon, label }) =>
        action(`view-${view}`, icon, label, () => {
          workbench.dispatch({ type: "setMode", mode: "agents" });
          input.onSetRoute(threadRoute(current.id, view));
        }))
      : []),
    // The window's panes: the same commands as the View menu.
    ...(shell ? [
      action("toggle-sidebar", "sidebar", (l) => l.cmdToggleSidebar, () => execute("workbench.view.toggleSidebar"), hint("workbench.view.toggleSidebar")),
      ...(shell.inspectorAvailable
        ? [action("toggle-auxiliary", "panel", (l) => l.cmdToggleInspector, () => execute("workbench.view.toggleAuxiliary"), hint("workbench.view.toggleAuxiliary"))]
        : []),
      ...(!inIde && current && showsConversation(route, executionEnabled)
        ? [action("toggle-changes", "changes", (l) => l.cmdToggleChanges, () => execute("workbench.view.toggleChanges"), hint("workbench.view.toggleChanges"))]
        : []),
      ...(workspace
        ? [
          action("toggle-panel", "shell", (l) => l.cmdTogglePanel, () => execute("workbench.view.togglePanel"), hint("workbench.view.togglePanel")),
          action("toggle-terminal", "shell", (l) => l.cmdToggleTerminal, () => execute("workbench.view.toggleTerminal"), hint("workbench.view.toggleTerminal")),
          action("toggle-debug-console", "debug", ideEntry((l) => l.cmdToggleDebugConsole), () => execute("workbench.view.toggleDebugConsole"), hint("workbench.view.toggleDebugConsole")),
        ]
        : []),
      action("reset-layout", "refresh", (l) => l.cmdResetLayout, () => execute("workbench.view.resetLayout")),
    ] : []),
    // "Settings" brings an open Settings tab forward on its pane (a first open lands on General);
    // an entry that names a pane goes to that pane.
    action("settings", "settings", (l) => l.settings, () => openSettings(), hint("app.settings")),
    action("models", "model", (l) => l.settingsModels, () => openSettings("models")),
    action("theme", darkNow ? "light" : "dark", (l) => l.paletteToggleTheme, () => input.onThemePreferenceChange(darkNow ? "light" : "dark")),
    action("language", "language", (l) => l.paletteSwitchLanguage, () => input.onLocaleChange(input.locale === "zh-CN" ? "en" : "zh-CN")),
  ];

  // The error toast's recovery action: where the user fixes what the error names.
  const recoveryKind = errorRecoveryKind(input.error);
  const recovery = recoveryKind ? {
    label: recoveryKind === "provider" ? labels.providerConfig
      : recoveryKind === "permissions" ? labels.permissions
        : workspace ? labels.reopenProject : labels.openProject,
    run: () => {
      input.onClearError();
      if (recoveryKind === "provider") {
        openSettings("models");
      } else if (recoveryKind === "permissions") {
        // The run settings live in the conversation's inspector. What is in front decides, not the
        // tab's position: a tab left on the Notebook shows the conversation while execution is off
        // (DESIGN §15.1), and moving it would rewrite a place the user did not leave.
        if (route.kind !== "new-task" && !showsConversation(route, executionEnabled)) {
          input.onSetRoute(current ? { kind: "thread", sessionId: current.id, view: "conversation" } : { kind: "new-task" });
        }
        input.onInspectorTabChange("run");
        input.onAuxiliaryChange({ view: "inspector", open: true });
      } else if (workspace) {
        input.onOpenWorkspace(workspace);
      } else {
        input.onPickWorkspace();
      }
    },
  } : undefined;

  const applyIdeEffect = (effect: IdeCommandEffect): boolean => {
    switch (effect.kind) {
      case "pass":
        return false;
      case "hideWindow":
        void bridge.hideWindow().catch(() => undefined);
        return true;
      case "apply":
        if (effect.action) workbench.dispatch(effect.action);
        if (effect.focusGroup) focusEditorGroup(effect.focusGroup);
        return true;
    }
  };

  // A thread's changes stand beside its conversation only; its other views have the whole pane.
  const changesAvailable = () => workbench.getState().mode === "agents" && Boolean(current) && showsConversation(route, executionEnabled);

  const execute = (command: CommandId): boolean => {
    const state = workbench.getState();
    const hasProject = Boolean(workspace);
    // While the IDE is in front the tab commands are about its editors (workbench/ide/ide-commands.ts).
    const ideEffect = hasProject && state.mode === "ide" ? ideTabCommand(state.ide, command) : null;
    if (ideEffect) return applyIdeEffect(ideEffect);
    const { tabs } = state.agents;
    const current_ = activeTab(state.agents);
    const activeIndex = tabs.findIndex((tab) => tab.id === current_.id);
    const shell = input.shell.current;
    const goTo = (index: number) => {
      const target = tabs[index];
      if (!target) return false;
      workbench.dispatch({ type: "activate", tabId: target.id });
      return true;
    };
    const step = (delta: 1 | -1) => {
      if (tabs.length < 2) return false;
      return goTo((activeIndex + delta + tabs.length) % tabs.length);
    };
    const onActive = (action: (tabId: string) => WorkbenchAction) => current_ ? dispatchChanged(action(current_.id)) : false;
    const showView = (view: IdeView) => {
      if (!hasProject) return false;
      input.ide.showView(view);
      return true;
    };

    switch (command) {
      case "workbench.palette.commands":
        // ⌘K over Go to File switches the overlay to the command palette, as in VS Code.
        if (!input.paletteOpen) input.ide.quickOpen.onClose();
        input.onPaletteOpenChange(!input.paletteOpen);
        return true;
      case "app.settings":
        openSettings();
        return true;
      case "settings.search":
        return focusSettingsSearch();
      case "sessions.search":
        return focusSessionsSearch();
      case "session.new":
      case "workbench.tab.new":
        if (!hasProject) return false;
        // While the IDE is in front a new conversation opens in its Agent panel; otherwise it is a new tab in Agents.
        if (state.mode === "ide") {
          shell?.revealInspector();
          input.onNewPanelConversation();
        } else {
          input.onNewTask();
        }
        return true;
      case "agent.ask":
      case "composer.focus":
      case "composer.pickModel":
        if (!hasProject) return false;
        if (state.mode === "ide") shell?.revealInspector();
        // An expanded inspector leaves the Agents composer mounted but inert. Reveal it before focus().
        else if (shell?.restoreMain) flushSync(shell.restoreMain);
        if (command === "agent.ask") return input.onAskAgent();
        return command === "composer.focus" ? input.onFocusComposer() : input.onPickModel();
      case "workbench.mode.agents":
      case "workbench.mode.ide":
        if (!hasProject) return false;
        workbench.dispatch({ type: "setMode", mode: command === "workbench.mode.ide" ? "ide" : "agents" });
        return true;
      case "ide.quickOpen":
        if (!hasProject) return false;
        input.onPaletteOpenChange(false);
        input.ide.openQuickOpen();
        return true;
      case "ide.view.explorer": return showView("explorer");
      case "ide.view.search": return showView("search");
      case "ide.view.scm": return showView("scm");
      case "ide.view.debug": return showView("debug");
      // Program debugging (module-4-debug DESIGN §3.11); the keymap only sends these with the IDE in front.
      case "debug.start": return input.debug.start();
      case "debug.stop": return input.debug.askStop();
      case "debug.stepOver": return input.debug.step("step_over");
      case "debug.stepInto": return input.debug.step("step_into");
      case "debug.stepOut": return input.debug.step("step_out");
      case "debug.toggleBreakpoint": {
        // The focused code editor's group: its file and its cursor line. A diff is not a place for one.
        const focused = document.activeElement?.closest<HTMLElement>("[data-ide-group]");
        const group = state.ide.groups.find((item) => item.id === focused?.dataset.ideGroup);
        const editor = group?.editors.find((item) => item.id === group.activeEditorId);
        const line = focused ? cursorLineIn(focused) : 0;
        if (editor?.ref.kind !== "file" || line < 1) return false;
        input.debug.toggleBreakpointAt(editor.ref.key, line);
        return true;
      }
      case "workbench.tab.close":
        // A tab that cannot close (the permanent one) is the window's ⌘W: hide it, never quit.
        if (current_.ref.kind !== "home") {
          workbench.dispatch({ type: "close", tabId: current_.id });
        } else {
          void bridge.hideWindow().catch(() => undefined);
        }
        return true;
      case "workbench.tab.reopenClosed": {
        const before = tabs.length;
        workbench.dispatch({ type: "reopen", valid: reopenValid(sessionIds) });
        return workbench.getState().agents.tabs.length > before;
      }
      case "workbench.tab.next":
        return step(1);
      case "workbench.tab.previous":
        return step(-1);
      case "workbench.tab.goTo.1": return goTo(0);
      case "workbench.tab.goTo.2": return goTo(1);
      case "workbench.tab.goTo.3": return goTo(2);
      case "workbench.tab.goTo.4": return goTo(3);
      case "workbench.tab.goTo.5": return goTo(4);
      case "workbench.tab.goTo.6": return goTo(5);
      case "workbench.tab.goTo.7": return goTo(6);
      case "workbench.tab.goTo.8": return goTo(7);
      case "workbench.tab.goToLast":
        if (!hasProject) return false;
        return goTo(tabs.length - 1);
      case "workbench.tab.closeOthers":
        return onActive((tabId) => ({ type: "closeOthers", tabId }));
      case "workbench.tab.closeToRight":
        return onActive((tabId) => ({ type: "closeToRight", tabId }));
      case "workbench.tab.closeAll":
        return dispatchChanged({ type: "closeAll" });
      case "workbench.tab.pin":
        return onActive((tabId) => ({ type: "pin", tabId }));
      case "workbench.tab.unpin":
        return onActive((tabId) => ({ type: "unpin", tabId }));
      case "workbench.navigate.back":
        return dispatchChanged({ type: "back" });
      case "workbench.navigate.forward":
        return dispatchChanged({ type: "forward" });
      case "workbench.view.toggleSidebar":
        if (!shell) return false;
        shell.toggleSidebar();
        return true;
      case "workbench.view.toggleAuxiliary":
        if (!shell?.inspectorAvailable) return false;
        // Over the changes it brings the inspector; the column itself stays.
        if (state.mode === "agents" && input.auxiliary.view !== "inspector") input.onAuxiliaryChange({ view: "inspector", open: true });
        else shell.toggleInspector();
        return true;
      case "workbench.view.toggleChanges": {
        if (!changesAvailable()) return false;
        const { view, open } = input.auxiliary;
        input.onAuxiliaryChange({ view: "changes", open: view !== "changes" || !open });
        return true;
      }
      case "workbench.view.togglePanel":
        if (!shell) return false;
        shell.toggleBottom();
        return true;
      case "workbench.view.toggleTerminal":
        if (!hasProject) return false;
        input.panel.toggleTerminal();
        return true;
      case "workbench.view.toggleDebugConsole":
        // The console is the IDE's: from Agents it brings the IDE to the front on it.
        if (!hasProject) return false;
        input.panel.toggleConsole();
        if (state.mode !== "ide") workbench.dispatch({ type: "setMode", mode: "ide" });
        return true;
      case "workbench.view.resetLayout":
        if (!shell) return false;
        shell.resetLayout();
        return true;
      case "workbench.view.focusNextRegion":
        return focusRegion(1);
      case "workbench.view.focusPreviousRegion":
        return focusRegion(-1);
      // Control+Tab cycles in useKeybindings, which keeps the key while the cycle is held.
      case "workbench.tab.nextRecent":
      case "workbench.tab.previousRecent":
        return false;
      default: {
        const exhaustive: never = command;
        return exhaustive;
      }
    }
  };

  // Overlay rule: while a modal layer is open only the palette and Settings respond, so ⌘W cannot
  // close a tab behind a dialog. The Settings sheet is itself a modal: its search answers ⌘F unless
  // another dialog is over it.
  const run = (command: CommandId): boolean => {
    const blocked = command === "settings.search" ? modalOpen(document, ".settings-sheet") : modalOpen();
    if (blocked && command !== "workbench.palette.commands" && command !== "app.settings") return false;
    return execute(command);
  };
  const runRef = useRef(run);
  runRef.current = run;

  // Settings is on screen: the sheet, or the Settings tab or editor in front (`settings.search`).
  const settingsVisible = (): boolean => {
    if (!workspace) return settings.open;
    const state = workbench.getState();
    return state.mode === "ide" ? activeEditor(state.ide)?.ref.kind === "settings" : activeTab(state.agents).ref.kind === "settings";
  };
  // All Sessions is in front (`sessions.search`).
  const sessionsVisible = (): boolean => {
    const state = workbench.getState();
    return Boolean(workspace) && state.mode === "agents" && routePage(tabRoute(activeTab(state.agents))) === "sessions";
  };

  useKeybindings({
    context: () => ({
      ...keyContext(Boolean(workspace), Boolean(input.shell.current?.inspectorAvailable)),
      changesAvailable: changesAvailable(),
      settingsVisible: settingsVisible(),
      sessionsVisible: sessionsVisible(),
      ideFront: workbench.getState().mode === "ide",
    }),
    run: (command) => runRef.current(command),
  });

  // Where focus last was in each region, for F6 (focus-regions.ts).
  useEffect(() => trackRegionFocus(), []);
  // The native menu bar (macOS) sends the commands the keymap resolves to.
  useEffect(() => onMenuCommand((item) => {
    const command = menuCommandId(item);
    if (command) runRef.current(command);
  }), []);
  useEffect(() => { void installNativeMenu(input.locale); }, [input.locale]);

  return { run, navigate, openSessionsFolder, openSettings, closeSettings, openThread, openTimeline, paletteActions, recovery };
}

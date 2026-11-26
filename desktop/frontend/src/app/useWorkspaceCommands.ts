import { createElement, useEffect, useMemo, useRef, type MutableRefObject } from "react";
import type { PaletteAction } from "../components/app-shell/CommandPalette";
import type { ShellActions } from "../components/app-shell/AppShell";
import { Icon } from "../components/primitives/Icon";
import type { IconName } from "../components/primitives/icons";
import type { SettingsPane } from "../components/settings/SettingsSheet";
import { focusSettingsSearch } from "../components/settings/SettingsSearch";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { ThemePreference } from "../lib/theme";
import type { Session } from "../types";
import type { InspectorTab } from "../components/inspector/inspector-types";
import { installNativeMenu, menuCommandId } from "../lib/native-menu";
import { bridge, onMenuCommand } from "../lib/bridge";
import { errorRecoveryKind } from "./error-recovery";
import { workbench } from "../workbench/store/store";
import { activeTab, canGoBack, canGoForward } from "../workbench/store/reducer";
import { activeEditor } from "../workbench/store/ide-reducer";
import type { IdeView, WorkbenchAction, WorkbenchState } from "../workbench/store/types";
import { ideTabCommand, type IdeCommandEffect } from "../workbench/ide/ide-commands";
import { SETTINGS_REF } from "../workbench/ide/resources";
import { focusEditorGroup } from "../components/ide/EditorArea";
import type { IdeController } from "./hooks/useIdeController";
import { keysFor, type CommandId } from "../workbench/commands/default-keybindings";
import { chordLabel } from "../workbench/commands/keymap";
import { keyContext, modalOpen, useKeybindings } from "./hooks/useKeybindings";
import { reopenValid } from "./hooks/useWorkbenchRoute";
import { routePage, type WorkspacePage, type WorkspaceRoute } from "./workspace-route";
import { tabRoute } from "./route-tabs";

/** Settings sheet state: `mounted` stays true after the first open so unsaved edits survive. */
export type SettingsState = { open: boolean; pane: SettingsPane; mounted: boolean };

type Input = {
  route: WorkspaceRoute;
  current?: Session;
  selectedSessionId: string;
  /** The IDE workspace's actions: its views, Go to File. */
  ide: IdeController;
  workbenchState: WorkbenchState;
  sessions: Session[];
  /** The window shell's actions (sidebar, inspector, bottom panel), set by AppShell while mounted. */
  shell: MutableRefObject<ShellActions | null>;
  workspace: string;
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
  onPickWorkspace: () => void;
  onLocaleChange: (locale: Locale) => void;
  onThemePreferenceChange: (theme: ThemePreference) => void;
  error: string;
  onClearError: () => void;
  onOpenWorkspace: (path: string) => void;
  /** Repairs a configuration file that still sets the retired subagentModel, then reloads. */
  onMigrateSubagentModel: () => void;
  onInspectorTabChange: (tab: InspectorTab) => void;
  onInspectorOpenChange: (open: boolean) => void;
};

function pageDefaultRoute(page: WorkspacePage): WorkspaceRoute {
  if (page === "threads") return { kind: "new-task" };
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

  const darkNow = typeof document !== "undefined" && document.documentElement.dataset.theme === "dark";
  const action = (id: string, icon: IconName, label: string, run: () => void, keys?: string): PaletteAction => ({
    id,
    icon: createElement(Icon, { name: icon, size: 15 }),
    label,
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
  const ideEntry = (label: string) => `${labels.modeIde}: ${label}`;
  const paletteActions: PaletteAction[] = [
    ...(workspace ? [action("new", "newThread", labels.newTask, () => execute("session.new"), hint("session.new"))] : []),
    action("open-project", "projectOpen", labels.openProjectEllipsis, input.onPickWorkspace),
    ...(workspace ? [
      inIde
        ? action("mode-agents", "modeAgents", labels.modeAgentsView, () => execute("workbench.mode.agents"), hint("workbench.mode.agents"))
        : action("mode-ide", "modeIde", labels.modeIdeView, () => execute("workbench.mode.ide"), hint("workbench.mode.ide")),
      action("quick-open", "file", labels.ideQuickOpen, () => execute("ide.quickOpen"), hint("ide.quickOpen")),
      action("page-threads", "discussion", labels.threadsPage, () => navigate("threads")),
      action("page-context", "context", labels.contextPage, () => navigate("context")),
      action("page-scm", "worktree", labels.sourceControl, () => navigate("scm")),
      // The agent catalog and the plugins are Settings panes (module-1-shell DESIGN §7.6).
      action("settings-agents", "agents", labels.settingsPaneEntry.replace("{pane}", labels.settingsAgents), () => openSettings("agents")),
      action("settings-plugins", "plugin", labels.settingsPaneEntry.replace("{pane}", labels.settingsPlugins), () => openSettings("plugins")),
      action("ide-explorer", "explorer", ideEntry(labels.ideExplorer), () => execute("ide.view.explorer"), hint("ide.view.explorer")),
      action("ide-search", "search", ideEntry(labels.ideSearch), () => execute("ide.view.search"), hint("ide.view.search")),
      action("ide-scm", "worktree", ideEntry(labels.sourceControl), () => execute("ide.view.scm"), hint("ide.view.scm")),
      action("ide-debug", "debug", ideEntry(labels.ideDebug), () => execute("ide.view.debug"), hint("ide.view.debug")),
    ] : []),
    ...(workspace && canCloseTab
      ? [action("close-tab", "close", labels.tabClose, () => execute("workbench.tab.close"), hint("workbench.tab.close"))]
      : []),
    ...(workspace && canReopenTab
      ? [action("reopen-tab", "history", labels.tabReopenClosed, () => execute("workbench.tab.reopenClosed"), hint("workbench.tab.reopenClosed"))]
      : []),
    ...(workspace && !inIde && canGoBack(active)
      ? [action("back", "back", labels.navBack, () => execute("workbench.navigate.back"), hint("workbench.navigate.back"))]
      : []),
    ...(workspace && !inIde && canGoForward(active)
      ? [action("forward", "forward", labels.navForward, () => execute("workbench.navigate.forward"), hint("workbench.navigate.forward"))]
      : []),
    ...(current && route.kind === "thread"
      ? [action("changes", "changes", labels.changesView, () => {
        workbench.dispatch({ type: "setMode", mode: "agents" });
        input.onSetRoute({ kind: "review", sessionId: current.id });
      })]
      : []),
    // "Settings" brings an open Settings tab forward on its pane (a first open lands on General);
    // an entry that names a pane goes to that pane.
    action("settings", "settings", labels.settings, () => openSettings(), hint("app.settings")),
    action("models", "model", labels.settingsModels, () => openSettings("models")),
    action("theme", darkNow ? "light" : "dark", labels.paletteToggleTheme, () => input.onThemePreferenceChange(darkNow ? "light" : "dark")),
    action("language", "language", labels.paletteSwitchLanguage, () => input.onLocaleChange(input.locale === "zh-CN" ? "en" : "zh-CN")),
  ];

  // The error toast's recovery action: where the user fixes what the error names.
  const recoveryKind = errorRecoveryKind(input.error);
  const recovery = recoveryKind ? {
    label: recoveryKind === "provider" ? labels.providerConfig
      : recoveryKind === "permissions" ? labels.permissions
        : recoveryKind === "migrate" ? labels.subagentModelMigrate
          : workspace ? labels.reopenProject : labels.openProject,
    run: () => {
      input.onClearError();
      if (recoveryKind === "migrate") {
        input.onMigrateSubagentModel();
      } else if (recoveryKind === "provider") {
        openSettings("models");
      } else if (recoveryKind === "permissions") {
        if (route.kind !== "new-task" && route.kind !== "thread") {
          input.onSetRoute(current ? { kind: "thread", sessionId: current.id } : { kind: "new-task" });
        }
        input.onInspectorTabChange("run");
        input.onInspectorOpenChange(true);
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
        input.onPaletteOpenChange(!input.paletteOpen);
        return true;
      case "app.settings":
        openSettings();
        return true;
      case "settings.search":
        return focusSettingsSearch();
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
        if (!hasProject) return false;
        if (state.mode === "ide") shell?.revealInspector();
        return input.onAskAgent();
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
        shell.toggleInspector();
        return true;
      case "workbench.view.togglePanel":
        if (!shell) return false;
        shell.toggleBottom();
        return true;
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

  useKeybindings({
    context: () => ({ ...keyContext(Boolean(workspace), Boolean(input.shell.current?.inspectorAvailable)), settingsVisible: settingsVisible() }),
    run: (command) => runRef.current(command),
  });

  // The native menu bar (macOS) sends the commands the keymap resolves to.
  useEffect(() => onMenuCommand((command) => runRef.current(menuCommandId(command))), []);
  useEffect(() => { void installNativeMenu(input.locale); }, [input.locale]);

  return { run, navigate, openSettings, closeSettings, paletteActions, recovery };
}

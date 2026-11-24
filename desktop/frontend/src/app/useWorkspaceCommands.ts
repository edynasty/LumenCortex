import { createElement, useEffect, useMemo, useRef, type MutableRefObject } from "react";
import type { PaletteAction } from "../components/app-shell/CommandPalette";
import type { ShellActions } from "../components/app-shell/AppShell";
import { Icon } from "../components/primitives/Icon";
import type { IconName } from "../components/primitives/icons";
import type { SettingsPane } from "../components/settings/SettingsSheet";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { ThemePreference } from "../lib/theme";
import type { Session } from "../types";
import type { InspectorTab } from "../components/inspector/inspector-types";
import { installNativeMenu, menuCommandId } from "../lib/native-menu";
import { bridge, onMenuCommand } from "../lib/bridge";
import { errorRecoveryKind } from "./error-recovery";
import { workbench } from "../workbench/store/store";
import { activeTab, canGoBack, canGoForward } from "../workbench/store/reducer";
import type { WorkbenchAction, WorkbenchState } from "../workbench/store/types";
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

  // With a project open Settings is a tab in the main pane; the sheet remains on the welcome screen.
  // Without a pane, an open settings tab is only focused (it keeps the pane it was on); with one, the tab
  // navigates to that pane (history +1). Without a project the sheet opens on the given pane.
  const openSettings = (pane?: SettingsPane) => {
    input.onPaletteOpenChange(false);
    if (!input.workspace) {
      input.onSettingsChange({ open: true, pane: pane ?? settings.pane, mounted: true });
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
  // showed (a thread, a checkout); without one, the page's default route opens in a tab.
  const navigate = (page: WorkspacePage) => {
    if (settings.open) closeSettings();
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
  const paletteActions: PaletteAction[] = [
    ...(workspace ? [action("new", "newThread", labels.newTask, input.onNewTask, hint("session.new"))] : []),
    action("open-project", "projectOpen", labels.openProjectEllipsis, input.onPickWorkspace),
    ...(workspace ? [
      action("page-threads", "discussion", labels.threadsPage, () => navigate("threads")),
      action("page-context", "context", labels.contextPage, () => navigate("context")),
      action("page-scm", "worktree", labels.sourceControl, () => navigate("scm")),
      action("page-agents", "agents", labels.agentsPage, () => navigate("agents")),
      action("page-plugins", "plugin", labels.pluginsPage, () => navigate("plugins")),
    ] : []),
    ...(workspace && active.ref.kind !== "home"
      ? [action("close-tab", "close", labels.tabClose, () => execute("workbench.tab.close"), hint("workbench.tab.close"))]
      : []),
    ...(workspace && input.workbenchState.agents.closed.length > 0
      ? [action("reopen-tab", "history", labels.tabReopenClosed, () => execute("workbench.tab.reopenClosed"), hint("workbench.tab.reopenClosed"))]
      : []),
    ...(workspace && canGoBack(active)
      ? [action("back", "back", labels.navBack, () => execute("workbench.navigate.back"), hint("workbench.navigate.back"))]
      : []),
    ...(workspace && canGoForward(active)
      ? [action("forward", "forward", labels.navForward, () => execute("workbench.navigate.forward"), hint("workbench.navigate.forward"))]
      : []),
    ...(current && route.kind === "thread"
      ? [action("changes", "changes", labels.changesView, () => input.onSetRoute({ kind: "review", sessionId: current.id }))]
      : []),
    action("settings", "settings", labels.settings, () => openSettings("general"), hint("app.settings")),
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

  const execute = (command: CommandId): boolean => {
    const state = workbench.getState();
    const { tabs } = state.agents;
    const current_ = activeTab(state.agents);
    const activeIndex = tabs.findIndex((tab) => tab.id === current_.id);
    const hasProject = Boolean(workspace);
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

    switch (command) {
      case "workbench.palette.commands":
        input.onPaletteOpenChange(!input.paletteOpen);
        return true;
      case "app.settings":
        openSettings("general");
        return true;
      case "session.new":
      case "workbench.tab.new":
        if (!hasProject) return false;
        input.onNewTask();
        return true;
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
  // close a tab behind a dialog.
  const run = (command: CommandId): boolean => {
    if (modalOpen() && command !== "workbench.palette.commands" && command !== "app.settings") return false;
    return execute(command);
  };
  const runRef = useRef(run);
  runRef.current = run;

  useKeybindings({
    context: () => keyContext(Boolean(workspace), Boolean(input.shell.current?.inspectorAvailable)),
    run: (command) => runRef.current(command),
  });

  // The native menu bar (macOS) sends the commands the keymap resolves to.
  useEffect(() => onMenuCommand((command) => runRef.current(menuCommandId(command))), []);
  useEffect(() => { void installNativeMenu(input.locale); }, [input.locale]);

  return { run, navigate, openSettings, closeSettings, paletteActions, recovery };
}

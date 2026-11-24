import { createElement, useEffect, useRef } from "react";
import type { PaletteAction } from "../components/app-shell/CommandPalette";
import { Icon } from "../components/primitives/Icon";
import type { IconName } from "../components/primitives/icons";
import type { SettingsPane } from "../components/settings/SettingsSheet";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import type { ThemePreference } from "../lib/theme";
import type { Session } from "../types";
import type { InspectorTab } from "../components/inspector/inspector-types";
import { installNativeMenu, menuOwnsKey } from "../lib/native-menu";
import { onMenuCommand } from "../lib/bridge";
import { errorRecoveryKind } from "./error-recovery";
import { workbench } from "../workbench/store/store";
import type { WorkbenchState } from "../workbench/store/types";
import { routePage, type WorkspacePage, type WorkspaceRoute } from "./workspace-route";
import { tabRoute } from "./route-tabs";

/** Settings sheet state: `mounted` stays true after the first open so unsaved edits survive. */
export type SettingsState = { open: boolean; pane: SettingsPane; mounted: boolean };

type Input = {
  route: WorkspaceRoute;
  current?: Session;
  selectedSessionId: string;
  workbenchState: WorkbenchState;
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

/**
 * Page navigation, the Settings sheet, the command palette's actions and the app shortcuts
 * (⌘K palette, ⌘, settings, ⌘N new thread, ⌘1–5 pages) and the error toast's recovery action.
 * ⌘B / ⌘I belong to the window shell.
 */
export function useWorkspaceCommands(input: Input) {
  const { route, current, workspace, labels, settings } = input;

  const openSettings = (pane: SettingsPane) => {
    input.onPaletteOpenChange(false);
    input.onSettingsChange({ open: true, pane, mounted: true });
  };
  const closeSettings = () => input.onSettingsChange({ ...settings, open: false });

  // A rail page focuses the most recently used tab that shows it, so each page reopens what it last
  // showed (a thread, a checkout); without one, the page's default route opens in a tab.
  const navigate = (page: WorkspacePage) => {
    if (settings.open) closeSettings();
    const { mru, tabs } = input.workbenchState;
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
  const paletteActions: PaletteAction[] = [
    ...(workspace ? [action("new", "newThread", labels.newTask, input.onNewTask, "⌘N")] : []),
    action("open-project", "projectOpen", labels.openProjectEllipsis, input.onPickWorkspace),
    ...(workspace ? [
      action("page-threads", "discussion", labels.threadsPage, () => navigate("threads"), "⌘1"),
      action("page-context", "context", labels.contextPage, () => navigate("context"), "⌘2"),
      action("page-scm", "worktree", labels.sourceControl, () => navigate("scm"), "⌘3"),
      action("page-agents", "agents", labels.agentsPage, () => navigate("agents"), "⌘4"),
      action("page-plugins", "plugin", labels.pluginsPage, () => navigate("plugins"), "⌘5"),
    ] : []),
    ...(current && route.kind === "thread"
      ? [action("changes", "changes", labels.changesView, () => input.onSetRoute({ kind: "review", sessionId: current.id }))]
      : []),
    action("settings", "settings", labels.settings, () => openSettings("general"), "⌘,"),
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

  // A ref keeps the listener stable while it always sees the latest state.
  const latest = useRef({ input, navigate, openSettings });
  latest.current = { input, navigate, openSettings };
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey) return;
      const { input: now, navigate: go, openSettings: settingsAt } = latest.current;
      const key = event.key.toLowerCase();
      if (menuOwnsKey(key)) return;
      const hasProject = Boolean(now.workspace);
      let handled = true;
      if (key === "k") now.onPaletteOpenChange(!now.paletteOpen);
      else if (key === ",") settingsAt("general");
      else if (key === "n" && hasProject) now.onNewTask();
      else if (key === "1" && hasProject) go("threads");
      else if (key === "2" && hasProject) go("context");
      else if (key === "3" && hasProject) go("scm");
      else if (key === "4" && hasProject) go("agents");
      else if (key === "5" && hasProject) go("plugins");
      else handled = false;
      if (handled) event.preventDefault();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  // The native menu bar (macOS) sends the same commands the keys above would.
  useEffect(() => onMenuCommand((command) => {
    const { input: now, openSettings: settingsAt } = latest.current;
    if (command === "palette") now.onPaletteOpenChange(!now.paletteOpen);
    else if (command === "settings") settingsAt("general");
    else if (command === "new-thread" && now.workspace) now.onNewTask();
  }), []);
  useEffect(() => { void installNativeMenu(input.locale); }, [input.locale]);

  return { navigate, openSettings, closeSettings, paletteActions, recovery };
}

import type { SettingsPane } from "../components/settings/SettingsSheet";
import type { SessionsFolder, SessionsLayout } from "../components/sessions/sessions-model";

// Top-level pages of the global rail: work, not configuration (module-1-shell DESIGN §7.6). Settings is a
// tab while a project is open (the sheet remains on the welcome screen); the route only names the pane.
export type WorkspacePage = "threads" | "sessions" | "scm" | "context";

export type WorkspaceRoute =
  | { kind: "new-task" }
  | { kind: "thread"; sessionId: string }
  // The thread's Changes view (toolbar segmented control), reviewing its runtime's diff.
  | { kind: "review"; sessionId: string }
  // All Sessions: every session of the project, one folder at a time, as a list or a board.
  | { kind: "sessions"; folder: SessionsFolder; layout: SessionsLayout }
  // Source Control: the project checkout ("main") or one session's worktree.
  | { kind: "scm"; checkout: "main" | string }
  | { kind: "context" }
  // Settings as a tab: one settings view, showing the given pane.
  | { kind: "settings"; pane: SettingsPane };

export function routeSessionId(route: WorkspaceRoute): string {
  return route.kind === "thread" || route.kind === "review" ? route.sessionId : "";
}

export function routePage(route: WorkspaceRoute): WorkspacePage {
  if (route.kind === "sessions") return "sessions";
  if (route.kind === "scm") return "scm";
  if (route.kind === "context") return "context";
  // Settings keeps the thread list in the sidebar; its own navigation lives inside the tab.
  return "threads";
}

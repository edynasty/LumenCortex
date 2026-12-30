import type { SettingsPane } from "../components/settings/SettingsSheet";
import type { SessionsFolder, SessionsLayout } from "../components/sessions/sessions-model";
import type { AgentsPage } from "../workbench/contributions/views";

// Top-level pages of the global rail: work, not configuration (module-1-shell DESIGN §7.6). Settings is a
// tab while a project is open (the sheet remains on the welcome screen); the route only names the pane.
// The pages themselves are the workbench's view contributions (workbench/contributions/views.ts).
export type WorkspacePage = AgentsPage;

/**
 * A session tab's views (module-2-agents DESIGN §14.1, §15, LC-D17): what was said, what changed, what
 * happened and who is doing it, and what was computed. One tab, one history. The Notebook view exists
 * only while Core's execution runtimes are on; a tab left on it shows the conversation otherwise.
 */
export type ThreadView = "conversation" | "changes" | "timeline" | "notebook";
export const THREAD_VIEWS: readonly ThreadView[] = ["conversation", "changes", "timeline", "notebook"];

export type WorkspaceRoute =
  | { kind: "new-task" }
  // A session tab on one of its views. No view means "as the tab was left" when focusing another tab
  // and the conversation when read back from a tab: a tab's route always names a non-default view.
  | { kind: "thread"; sessionId: string; view?: ThreadView }
  // All Sessions: every session of the project, one folder at a time, as a list or a board.
  | { kind: "sessions"; folder: SessionsFolder; layout: SessionsLayout }
  // Source Control: the project checkout ("main") or one session's worktree.
  | { kind: "scm"; checkout: "main" | string }
  | { kind: "context" }
  // The first Muse connection takes this handoff. Neither the text nor its acknowledgement belongs in tab history.
  | { kind: "muse"; initialObjective?: string; onObjectiveConsumed?: () => void }
  // Settings as a tab: one settings view, showing the given pane.
  | { kind: "settings"; pane: SettingsPane };

export function routeSessionId(route: WorkspaceRoute): string {
  return route.kind === "thread" ? route.sessionId : "";
}

/** The view a session route shows; the conversation when it names none. */
export function threadView(route: WorkspaceRoute): ThreadView {
  return route.kind === "thread" ? route.view ?? "conversation" : "conversation";
}

/**
 * The view a session tab shows given what this host can run: a route left on the Notebook (an earlier
 * process with execution on) shows the conversation while execution is off. The route is kept, so the
 * view comes back when the host turns execution on again.
 */
export function shownThreadView(route: WorkspaceRoute, executionEnabled: boolean): ThreadView {
  const view = threadView(route);
  return view === "notebook" && !executionEnabled ? "conversation" : view;
}

/**
 * Whether the page in front is a session's conversation, which is what carries the Agents inspector
 * (module-2-agents DESIGN §8): the Changes, Timeline and Notebook views have their own detail, and a
 * tab left on the Notebook shows the conversation while execution is off, so it carries the inspector
 * too.
 */
export function showsConversation(route: WorkspaceRoute, executionEnabled: boolean): boolean {
  return route.kind === "thread" && shownThreadView(route, executionEnabled) === "conversation";
}

/** The Agents pages whose right-hand column is the inspector: the new task, and a conversation. */
export function carriesInspector(route: WorkspaceRoute, executionEnabled: boolean): boolean {
  return route.kind === "new-task" || showsConversation(route, executionEnabled);
}

/** A session route on a view, written the way a tab reads it back (the conversation names no view). */
export function threadRoute(sessionId: string, view: ThreadView): WorkspaceRoute {
  return view === "conversation" ? { kind: "thread", sessionId } : { kind: "thread", sessionId, view };
}

export function routePage(route: WorkspaceRoute): WorkspacePage {
  if (route.kind === "sessions") return "sessions";
  if (route.kind === "scm") return "scm";
  if (route.kind === "context") return "context";
  if (route.kind === "muse") return "muse";
  // Settings keeps the thread list in the sidebar; its own navigation lives inside the tab.
  return "threads";
}

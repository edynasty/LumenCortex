import { currentPosition } from "../workbench/store/reducer";
import { HOME_REF, type Position, type ResourceRef, type Tab } from "../workbench/store/types";
import type { SettingsPane } from "../components/settings/SettingsSheet";
import { SESSIONS_FOLDERS } from "../components/sessions/sessions-model";
import { THREAD_VIEWS, threadRoute, type ThreadView, type WorkspaceRoute } from "./workspace-route";

const PAGE_KEYS = ["sessions", "scm", "context", "muse"];
const PANES: SettingsPane[] = ["general", "models", "agents", "permissions", "mcp", "skills", "plugins", "debug", "workspace", "shortcuts", "about"];

/**
 * Rail pages that moved into Settings (module-1-shell DESIGN §7.6, RC-DEL-03), with the pane each one
 * became. A saved tab of one comes back as the Settings tab on that pane instead of disappearing.
 */
const RETIRED_PAGES: Record<string, SettingsPane> = { agents: "agents", plugins: "plugins" };

/** A saved settings position's pane; anything unknown (say, from a newer build) is General. */
export function settingsPaneOf(view: string | undefined): SettingsPane {
  return view && (PANES as string[]).includes(view) ? (view as SettingsPane) : "general";
}

/** Where a saved tab of a retired page goes: the Settings tab on the page's pane; null for any other ref. */
export function retiredPageTarget(ref: ResourceRef): { ref: ResourceRef; position: Position } | null {
  const pane = ref.kind === "page" && Object.hasOwn(RETIRED_PAGES, ref.key) ? RETIRED_PAGES[ref.key] : undefined;
  return pane ? routeTarget({ kind: "settings", pane }) : null;
}

/** Where a route lives in the workbench: the tab's resource and the position inside it. */
export function routeTarget(route: WorkspaceRoute): { ref: ResourceRef; position: Position } {
  switch (route.kind) {
    case "new-task":
      return { ref: { ...HOME_REF }, position: {} };
    case "thread":
      // The view is a place in the tab (module-2-agents DESIGN §14.1): each switch is a history entry.
      return { ref: { kind: "session", key: route.sessionId }, position: route.view && route.view !== "conversation" ? { view: route.view } : {} };
    case "sessions":
      // The layout is the view and the folder the anchor: both are places, so each change is a history entry.
      return { ref: { kind: "page", key: "sessions" }, position: { view: route.layout, anchor: route.folder } };
    case "scm":
      return { ref: { kind: "page", key: "scm" }, position: { view: route.checkout } };
    case "muse":
    case "context":
      return { ref: { kind: "page", key: route.kind }, position: {} };
    case "settings":
      return { ref: { kind: "settings", key: "" }, position: { view: route.pane } };
  }
}

/** The route a tab shows: the inverse of routeTarget, with unknown refs falling back to the new-task tab. */
export function tabRoute(tab: Tab): WorkspaceRoute {
  const { ref } = tab;
  if (!knownRef(ref) || ref.kind === "home") return { kind: "new-task" };
  if (ref.kind === "session") {
    // A view this build does not know (say, from a newer build) shows the conversation.
    const view = currentPosition(tab).view;
    return threadRoute(ref.key, (THREAD_VIEWS as readonly string[]).includes(view ?? "") ? (view as ThreadView) : "conversation");
  }
  if (ref.kind === "settings") return { kind: "settings", pane: settingsPaneOf(currentPosition(tab).view) };
  if (ref.key === "muse") return { kind: "muse" };
  if (ref.key === "sessions") {
    const { view, anchor } = currentPosition(tab);
    const folder = SESSIONS_FOLDERS.find((item) => item === anchor) ?? "all";
    return { kind: "sessions", folder, layout: view === "board" || view === "map" ? view : "list" };
  }
  return ref.key === "scm" ? { kind: "scm", checkout: currentPosition(tab).view || "main" } : { kind: "context" };
}

/** A ref this version of the app can show; anything else (say, from a newer build) is not restored. */
export function knownRef(ref: ResourceRef): boolean {
  if (ref.kind === "home") return ref.key === "";
  if (ref.kind === "settings") return ref.key === "";
  if (ref.kind === "session") return ref.key !== "";
  return ref.kind === "page" && PAGE_KEYS.includes(ref.key);
}

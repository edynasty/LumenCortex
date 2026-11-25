import { currentPosition } from "../workbench/store/reducer";
import { HOME_REF, type Position, type ResourceRef, type Tab } from "../workbench/store/types";
import type { SettingsPane } from "../components/settings/SettingsSheet";
import type { WorkspaceRoute } from "./workspace-route";

const PAGE_KEYS = ["scm", "context", "agents", "plugins"];
const PANES: SettingsPane[] = ["general", "models", "permissions", "mcp", "skills", "plugins", "workspace", "shortcuts", "about"];

/** A saved settings position's pane; anything unknown (say, from a newer build) is General. */
export function settingsPaneOf(view: string | undefined): SettingsPane {
  return view && (PANES as string[]).includes(view) ? (view as SettingsPane) : "general";
}

/** Where a route lives in the workbench: the tab's resource and the position inside it. */
export function routeTarget(route: WorkspaceRoute): { ref: ResourceRef; position: Position } {
  switch (route.kind) {
    case "new-task":
      return { ref: { ...HOME_REF }, position: {} };
    case "thread":
      return { ref: { kind: "session", key: route.sessionId }, position: {} };
    case "review":
      return { ref: { kind: "session", key: route.sessionId }, position: { view: "changes" } };
    case "scm":
      return { ref: { kind: "page", key: "scm" }, position: { view: route.checkout } };
    case "context":
    case "agents":
    case "plugins":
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
    return currentPosition(tab).view === "changes"
      ? { kind: "review", sessionId: ref.key }
      : { kind: "thread", sessionId: ref.key };
  }
  if (ref.kind === "settings") return { kind: "settings", pane: settingsPaneOf(currentPosition(tab).view) };
  switch (ref.key) {
    case "scm": {
      const checkout = currentPosition(tab).view;
      return { kind: "scm", checkout: checkout || "main" };
    }
    case "context":
      return { kind: "context" };
    case "agents":
      return { kind: "agents" };
    default:
      return { kind: "plugins" };
  }
}

/** A ref this version of the app can show; anything else (say, from a newer build) is not restored. */
export function knownRef(ref: ResourceRef): boolean {
  if (ref.kind === "home") return ref.key === "";
  if (ref.kind === "settings") return ref.key === "";
  if (ref.kind === "session") return ref.key !== "";
  return ref.kind === "page" && PAGE_KEYS.includes(ref.key);
}

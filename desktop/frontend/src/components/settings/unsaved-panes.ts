/*
 * Which settings panes hold an unsaved edit (module-1-shell DESIGN §7.5): the navigation marks those
 * panes, and the Settings tab of either workspace is marked while any of them is.
 */
import { useDraftEditors, type DraftEditor } from "./draft-store";
import type { SettingsPane } from "./SettingsView";

/** The pane each draft editor belongs to; every editor has one. */
const DRAFT_PANE: Record<DraftEditor, SettingsPane> = {
  concurrency: "general",
  provider: "models",
  model: "models",
  advanced: "models",
  agent: "agents",
  permissions: "permissions",
  mcp: "mcp",
  skill: "skills",
};

/** The panes of a project's Settings that hold an unsaved edit; re-renders on every draft change. */
export function useUnsavedPanes(project: string): ReadonlySet<SettingsPane> {
  return new Set(useDraftEditors(project).map((editor) => DRAFT_PANE[editor]));
}

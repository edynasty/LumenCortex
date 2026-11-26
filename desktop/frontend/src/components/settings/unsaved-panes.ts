/*
 * Which settings panes hold an unsaved edit (module-1-shell DESIGN §7.5): the navigation marks those
 * panes, and the Settings tab of either workspace is marked while any of them is.
 */
import { useDraftEditors, type DraftEditor } from "./draft-store";
import type { SettingsPane } from "./SettingsView";

/** The pane each draft editor belongs to. */
const DRAFT_PANE: Partial<Record<DraftEditor, SettingsPane>> = {
  concurrency: "general",
  provider: "models",
  model: "models",
  advanced: "models",
  permissions: "permissions",
  mcp: "mcp",
  skill: "skills",
};

/** The panes of a project's Settings that hold an unsaved edit; re-renders on every draft change. */
export function useUnsavedPanes(project: string): ReadonlySet<SettingsPane> {
  return new Set(useDraftEditors(project).flatMap((editor) => DRAFT_PANE[editor] ?? []));
}

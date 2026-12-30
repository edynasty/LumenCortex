import { useEffect, useState } from "react";
import type { WorkbenchMode } from "../workbench/store/types";

// Pane geometry the user chose. UI preference only: no session or workspace data. Each workspace keeps
// its own (docs/desktop-2.0/DESIGN_DECISIONS.md RC-KEEP-01): folding the IDE's side bar leaves the
// Agents sidebar as it was.
// `inspectorWidth` is the right-hand column: the inspector in Agents, the Agent panel in the IDE. The Agents
// column can show a thread's changes instead, which want more room: `changesWidth`.
export type LayoutPreference = {
  sidebarCollapsed: boolean;
  sidebarWidth: number;
  inspectorWidth: number;
  changesWidth: number;
  terminalHeight: number;
};

export type PaneBounds = { min: number; max: number; initial: number };

/** The IDE's side bar, beside its activity bar. */
export const SIDEBAR_WIDTH: PaneBounds = { min: 216, max: 380, initial: 264 };
/** The Agents sidebar stands at the window's edge: its narrowest is as wide as the title row's controls over it. */
export const PROJECTS_WIDTH: PaneBounds = { min: 264, max: 420, initial: 288 };
// The usable window, not an arbitrary tool width, sets the drag limit (paneWidths).
const MAX_RIGHT = 7680;
export const INSPECTOR_WIDTH: PaneBounds = { min: 280, max: MAX_RIGHT, initial: 320 };
/** A thread's changes beside its conversation. */
export const CHANGES_WIDTH: PaneBounds = { min: 380, max: MAX_RIGHT, initial: 560 };
/** The IDE's Agent panel: wide enough for a conversation (docs/desktop-2.0/module-3-ide/DESIGN.md §3.1). */
export const AGENT_PANEL_WIDTH: PaneBounds = { min: 320, max: MAX_RIGHT, initial: 420 };
export const TERMINAL_HEIGHT: PaneBounds = { min: 140, max: 640, initial: 280 };

/** The bounds of a workspace's sidebar and of its right-hand column. */
export function paneBounds(mode: WorkbenchMode) {
  return mode === "ide" ? { sidebar: SIDEBAR_WIDTH, inspector: AGENT_PANEL_WIDTH } : { sidebar: PROJECTS_WIDTH, inspector: INSPECTOR_WIDTH };
}

/** Every pane at its default size, the side bar unfolded: View > Reset Layout (module-1-shell DESIGN §8.4). */
export function defaultLayoutPreference(mode: WorkbenchMode = "agents"): LayoutPreference {
  const { sidebar, inspector } = paneBounds(mode);
  return { sidebarCollapsed: false, sidebarWidth: sidebar.initial, inspectorWidth: inspector.initial, changesWidth: CHANGES_WIDTH.initial, terminalHeight: TERMINAL_HEIGHT.initial };
}

// The Agents key predates the IDE and is kept as it was, so no saved layout is lost. The IDE's is v2
// since its right column became the Agent panel: v1 never held a chosen width there (the IDE had no
// right column), only the inspector's default, so it is dropped rather than read as a panel width.
const STORAGE_KEYS: Record<WorkbenchMode, string> = { agents: "lcx-layout", ide: "lcx-layout-ide:v2" };
const RETIRED_IDE_KEY = "lcx-layout-ide";
// Pre-Lumen-Glass key; read once so an existing collapse choice survives the upgrade.
const LEGACY_COLLAPSED_KEY = "lcx-sidebar-collapsed";

function width(value: unknown, bounds: PaneBounds) {
  return typeof value === "number" && Number.isFinite(value)
    ? Math.round(Math.min(bounds.max, Math.max(bounds.min, value)))
    : bounds.initial;
}

export function initialLayoutPreference(mode: WorkbenchMode = "agents"): LayoutPreference {
  let stored: Partial<LayoutPreference> = {};
  try {
    stored = JSON.parse(localStorage.getItem(STORAGE_KEYS[mode]) || "{}") ?? {};
  } catch {
    stored = {};
  }
  const { sidebar, inspector } = paneBounds(mode);
  return {
    sidebarCollapsed: typeof stored.sidebarCollapsed === "boolean"
      ? stored.sidebarCollapsed
      : mode === "agents" && localStorage.getItem(LEGACY_COLLAPSED_KEY) === "1",
    sidebarWidth: width(stored.sidebarWidth, sidebar),
    inspectorWidth: width(stored.inspectorWidth, inspector),
    changesWidth: width(stored.changesWidth, CHANGES_WIDTH),
    terminalHeight: width(stored.terminalHeight, TERMINAL_HEIGHT),
  };
}

export function useLayoutPreference(mode: WorkbenchMode = "agents") {
  const [layout, setLayout] = useState(() => initialLayoutPreference(mode));

  useEffect(() => {
    localStorage.setItem(STORAGE_KEYS[mode], JSON.stringify(layout));
    localStorage.removeItem(mode === "agents" ? LEGACY_COLLAPSED_KEY : RETIRED_IDE_KEY);
  }, [layout, mode]);

  return [layout, setLayout] as const;
}

import { useEffect, useState } from "react";
import type { WorkbenchMode } from "../workbench/store/types";

// Pane geometry the user chose. UI preference only: no session or workspace data. Each workspace keeps
// its own (docs/desktop-2.0/DESIGN_DECISIONS.md RC-KEEP-01): folding the IDE's side bar leaves the
// Agents sidebar as it was.
// `inspectorWidth` is the right-hand column: the inspector in Agents, the Agent panel in the IDE.
export type LayoutPreference = {
  sidebarCollapsed: boolean;
  sidebarWidth: number;
  inspectorWidth: number;
  terminalHeight: number;
};

export const SIDEBAR_WIDTH = { min: 216, max: 380, initial: 264 };
export const INSPECTOR_WIDTH = { min: 280, max: 440, initial: 320 };
/** The IDE's Agent panel: wide enough for a conversation (docs/desktop-2.0/module-3-ide/DESIGN.md §3.1). */
export const AGENT_PANEL_WIDTH = { min: 320, max: 720, initial: 420 };
export const TERMINAL_HEIGHT = { min: 140, max: 640, initial: 280 };

/** The bounds of a workspace's right-hand column. */
export function rightColumnWidth(mode: WorkbenchMode) {
  return mode === "ide" ? AGENT_PANEL_WIDTH : INSPECTOR_WIDTH;
}

/** Every pane at its default size, the side bar unfolded: View > Reset Layout (module-1-shell DESIGN §8.4). */
export function defaultLayoutPreference(rightColumn: { initial: number } = INSPECTOR_WIDTH): LayoutPreference {
  return { sidebarCollapsed: false, sidebarWidth: SIDEBAR_WIDTH.initial, inspectorWidth: rightColumn.initial, terminalHeight: TERMINAL_HEIGHT.initial };
}

// The Agents key predates the IDE and is kept as it was, so no saved layout is lost. The IDE's is v2
// since its right column became the Agent panel: v1 never held a chosen width there (the IDE had no
// right column), only the inspector's default, so it is dropped rather than read as a panel width.
const STORAGE_KEYS: Record<WorkbenchMode, string> = { agents: "lcx-layout", ide: "lcx-layout-ide:v2" };
const RETIRED_IDE_KEY = "lcx-layout-ide";
// Pre-Lumen-Glass key; read once so an existing collapse choice survives the upgrade.
const LEGACY_COLLAPSED_KEY = "lcx-sidebar-collapsed";

function width(value: unknown, bounds: { min: number; max: number; initial: number }) {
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
  return {
    sidebarCollapsed: typeof stored.sidebarCollapsed === "boolean"
      ? stored.sidebarCollapsed
      : mode === "agents" && localStorage.getItem(LEGACY_COLLAPSED_KEY) === "1",
    sidebarWidth: width(stored.sidebarWidth, SIDEBAR_WIDTH),
    inspectorWidth: width(stored.inspectorWidth, rightColumnWidth(mode)),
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

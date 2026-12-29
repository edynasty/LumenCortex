/*
 * The right-hand columns of the workspaces (AppShell's InspectorSpec), each with its own width range,
 * docking width and names: in Agents the inspector or the thread's changes, in the IDE the Agent panel.
 */
import { useMemo } from "react";
import { AGENT_PANEL_DOCK_MIN, INSPECTOR_DOCK_MIN } from "../components/app-shell/AppShell";
import type { InspectorSpec } from "../components/app-shell/inspector-column";
import { IDE_MAIN_MIN } from "../components/app-shell/pane-widths";
import { shellCopy } from "../components/app-shell/shell-copy";
import type { AppCopy, Locale } from "../lib/i18n/app-copy";
import { AGENT_PANEL_WIDTH, CHANGES_WIDTH, INSPECTOR_WIDTH } from "../lib/layout-preference";

/** The Agents right-hand column: what it shows, and whether it is there. */
export type Auxiliary = {
  view: "inspector" | "changes";
  open: boolean;
  /** A file of a thread the changes are to show; another `nonce` asks for the same one again. */
  reveal?: { sessionId: string; path: string; line?: number; nonce: number };
};

type SpecLabels = Pick<AppCopy, "agentPanel" | "resizeAgentPanel" | "inspector" | "resizeInspector" | "changesView">;

export type InspectorSpecs = { agentPanel: InspectorSpec; inspector: InspectorSpec; changes: InspectorSpec };

export function useInspectorSpecs(labels: SpecLabels, locale: Locale): InspectorSpecs {
  return useMemo(() => ({
    // The panel's open state is remembered per project (`ide.chat.open`); in a window too narrow to dock
    // it, it opens as a drawer only when asked for (InspectorSpec.remembered).
    agentPanel: { bounds: AGENT_PANEL_WIDTH, dockMin: AGENT_PANEL_DOCK_MIN, mainMin: IDE_MAIN_MIN, label: labels.agentPanel, resizeLabel: labels.resizeAgentPanel, remembered: true },
    // One docking width for both: going from one to the other never closes the column.
    inspector: { bounds: INSPECTOR_WIDTH, dockMin: INSPECTOR_DOCK_MIN, label: labels.inspector, resizeLabel: labels.resizeInspector },
    changes: { bounds: CHANGES_WIDTH, dockMin: INSPECTOR_DOCK_MIN, label: labels.changesView, resizeLabel: shellCopy[locale].resizeChanges },
  }), [labels, locale]);
}

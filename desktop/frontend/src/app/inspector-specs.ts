/*
 * The two right-hand columns of the workspace (AppShell's InspectorSpec): the Agents inspector and the
 * IDE's Agent panel, each with its own width range, docking width and names.
 */
import { useMemo } from "react";
import { AGENT_PANEL_DOCK_MIN, INSPECTOR_DOCK_MIN } from "../components/app-shell/AppShell";
import type { InspectorSpec } from "../components/app-shell/inspector-column";
import { IDE_MAIN_MIN } from "../components/app-shell/pane-widths";
import type { AppCopy } from "../lib/i18n/app-copy";
import { AGENT_PANEL_WIDTH, INSPECTOR_WIDTH } from "../lib/layout-preference";

type SpecLabels = Pick<AppCopy, "agentPanel" | "resizeAgentPanel" | "inspector" | "resizeInspector">;

export type InspectorSpecs = { agentPanel: InspectorSpec; agentsInspector: InspectorSpec };

export function useInspectorSpecs(labels: SpecLabels): InspectorSpecs {
  return useMemo(() => ({
    // The panel's open state is remembered per project (`ide.chat.open`); in a window too narrow to dock
    // it, it opens as a drawer only when asked for (InspectorSpec.remembered).
    agentPanel: { bounds: AGENT_PANEL_WIDTH, dockMin: AGENT_PANEL_DOCK_MIN, mainMin: IDE_MAIN_MIN, label: labels.agentPanel, resizeLabel: labels.resizeAgentPanel, remembered: true },
    agentsInspector: { bounds: INSPECTOR_WIDTH, dockMin: INSPECTOR_DOCK_MIN, label: labels.inspector, resizeLabel: labels.resizeInspector },
  }), [labels]);
}

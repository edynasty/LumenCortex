import { describe, expect, it } from "vitest";
import { AGENT_PANEL_WIDTH, INSPECTOR_WIDTH, PROJECTS_WIDTH, SIDEBAR_WIDTH } from "../../lib/layout-preference";
import type { InspectorSpec } from "./inspector-column";
import { IDE_MAIN_MIN, MAIN_MIN, PANE_GAP, RAIL_W, paneWidths } from "./pane-widths";

const agents: InspectorSpec = { bounds: INSPECTOR_WIDTH, dockMin: 1240, label: "Activity panel", resizeLabel: "Resize" };
const ide: InspectorSpec = { bounds: AGENT_PANEL_WIDTH, dockMin: 1024, mainMin: IDE_MAIN_MIN, label: "Agent", resizeLabel: "Resize", remembered: true };

/** What the main pane is left with: the panes' share less the docked columns and the gap before the right one. */
function mainWidth(width: number, spec: InspectorSpec, sidebarWidth: number, inspectorWidth: number) {
  const rail = spec === ide;
  const sidebar = rail ? SIDEBAR_WIDTH : PROJECTS_WIDTH;
  const result = paneWidths({ width, compact: false, rail, layout: { sidebarWidth, inspectorWidth }, sidebar, spec, sidebarInline: true, inspectorInline: true });
  return { ...result, main: width - (rail ? RAIL_W : 0) - PANE_GAP - result.sidebarW - PANE_GAP - result.inspectorW };
}

describe("paneWidths", () => {
  it("leaves the IDE's editors their minimum at the width its Agent panel docks from", () => {
    const { sidebarW, inspectorW, main } = mainWidth(ide.dockMin, ide, SIDEBAR_WIDTH.initial, AGENT_PANEL_WIDTH.initial);
    expect({ sidebarW, inspectorW, main }).toEqual({ sidebarW: SIDEBAR_WIDTH.min, inspectorW: 344, main: IDE_MAIN_MIN });
  });

  // Whatever widths were saved (dragged to either end), once both columns fit at their minimums the main
  // pane keeps its own: the gaps are counted, and each workspace's minimum is its own.
  it("never takes the main pane below its workspace's minimum while the narrowest columns fit", () => {
    for (const [spec, mainMin, bounds] of [[agents, MAIN_MIN, PROJECTS_WIDTH], [ide, IDE_MAIN_MIN, SIDEBAR_WIDTH]] as const) {
      for (let width = spec.dockMin; width <= 2560; width += 7) {
        for (const sidebar of [bounds.min, bounds.initial, bounds.max]) {
          for (const inspector of [spec.bounds.min, spec.bounds.initial, spec.bounds.max]) {
            const result = mainWidth(width, spec, sidebar, inspector);
            expect(result.main, `${spec.label} @${width} sidebar ${sidebar} column ${inspector}`).toBeGreaterThanOrEqual(mainMin);
            expect(result.sidebarW).toBeGreaterThanOrEqual(bounds.min);
            expect(result.inspectorW).toBeGreaterThanOrEqual(spec.bounds.min);
            expect(result.sidebarW).toBeLessThanOrEqual(sidebar);
            expect(result.inspectorW).toBeLessThanOrEqual(inspector);
          }
        }
      }
    }
  });

  it("allows the right splitter to borrow the sidebar's spare width without reducing the main pane below its minimum", () => {
    for (const [spec, side, min] of [[agents, PROJECTS_WIDTH, MAIN_MIN], [ide, SIDEBAR_WIDTH, IDE_MAIN_MIN]] as const) {
      const { inspectorMax } = mainWidth(1920, spec, side.max, spec.bounds.initial);
      const result = mainWidth(1920, spec, side.max, inspectorMax);
      expect(result.sidebarW).toBe(side.min);
      expect(result.main).toBe(min);
      expect(result.inspectorW).toBeGreaterThan(1100);
    }
  });

  it("gives the saved widths back unchanged once the window has room for them", () => {
    expect(mainWidth(1920, agents, 300, 400)).toMatchObject({ sidebarW: 300, inspectorW: 400 });
    expect(mainWidth(1920, ide, 300, 600)).toMatchObject({ sidebarW: 300, inspectorW: 600 });
  });

  it("keeps the other workspace's column only where that workspace could dock it, within its own limits", () => {
    const kept = { mode: "ide", node: null, open: true, width: 700, spec: ide };
    const base = { compact: false, rail: false, sidebar: PROJECTS_WIDTH, layout: { sidebarWidth: 264, inspectorWidth: 320 }, spec: agents, sidebarInline: true, inspectorInline: false };
    expect(paneWidths({ ...base, width: 1000, kept }).kept).toBeUndefined();
    expect(paneWidths({ ...base, width: 1100, kept: { ...kept, open: false } }).kept).toBeUndefined();
    // 1100 - rail - inset - gap - the IDE's own minimum.
    expect(paneWidths({ ...base, width: 1100, kept }).kept?.width).toBe(1100 - RAIL_W - PANE_GAP - PANE_GAP - IDE_MAIN_MIN);
    expect(paneWidths({ ...base, width: 2000, kept }).kept?.width).toBe(700);
  });
});

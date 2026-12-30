/*
 * How AppShell shares the window's width between its columns: the rail (the IDE's), the sidebar, the main
 * pane and the right-hand column. Pure, so the arithmetic is tested without a layout engine (pane-widths.test.ts);
 * visual-tests/responsive.spec.ts measures the result in the browser.
 */
import type { LayoutPreference, PaneBounds } from "../../lib/layout-preference";
import type { InspectorSpec } from "./inspector-column";
import type { KeptInspector } from "./InspectorFrame";

export const RAIL_W = 52;
/** --pane-gap (tokens.css): the window body's right inset, and the gap before a docked right-hand column. */
export const PANE_GAP = 6;
/** The Agents main pane's minimum: the thread and its composer. */
export const MAIN_MIN = 460;
/**
 * The IDE's main pane (the editors) gets narrower than the Agents one before a column gives way, as in
 * VS Code: docked at 1024 beside the narrowest sidebar, the Agent panel leaves the editors 424px.
 */
export const IDE_MAIN_MIN = 400;

type Input = {
  width: number;
  /** A compact window has no right inset: the panes run to its edge. */
  compact: boolean;
  /** The workspace in front has a rail. Without one the main pane keeps an inset of its own while the sidebar is away. */
  rail: boolean;
  layout: Pick<LayoutPreference, "sidebarWidth" | "inspectorWidth">;
  sidebar: PaneBounds;
  spec: InspectorSpec;
  sidebarInline: boolean;
  inspectorInline: boolean;
  /** The other workspace's column, kept behind; it keeps a width its own workspace could dock it at. */
  kept?: KeptInspector;
};

/**
 * The docked columns' widths and drag limits. The sidebar gives way before the right-hand column, and
 * both before the main pane drops below its workspace's minimum (`spec.mainMin`, else MAIN_MIN). When even
 * the narrowest columns leave less than that, the columns keep their minimums and the main pane narrows.
 */
export function paneWidths({ width, compact, rail, layout, sidebar, spec, sidebarInline, inspectorInline, kept }: Input) {
  const inset = compact ? 0 : PANE_GAP;
  const panes = width - (rail ? RAIL_W : sidebarInline ? 0 : inset) - inset;
  const mainMin = spec.mainMin ?? MAIN_MIN;
  const inspectorReserved = inspectorInline ? PANE_GAP + layout.inspectorWidth : 0;
  const sidebarMax = Math.max(sidebar.min, Math.min(sidebar.max, panes - inspectorReserved - mainMin));
  const sidebarW = Math.min(layout.sidebarWidth, sidebarMax);
  // Dragging the right splitter can borrow the sidebar's spare room. Its saved width stays intact.
  const inspectorMax = Math.max(spec.bounds.min, Math.min(spec.bounds.max, panes - PANE_GAP - (sidebarInline ? sidebar.min : 0) - mainMin));
  const inspectorW = Math.min(layout.inspectorWidth, inspectorMax);
  const keptDocks = kept?.open && width >= kept.spec.dockMin;
  const keptMax = kept ? width - RAIL_W - inset - PANE_GAP - (kept.spec.mainMin ?? MAIN_MIN) : 0;
  return {
    sidebarMax,
    sidebarW,
    inspectorMax,
    inspectorW,
    kept: keptDocks && kept ? { ...kept, width: Math.max(kept.spec.bounds.min, Math.min(kept.spec.bounds.max, keptMax, kept.width)) } : undefined,
  };
}

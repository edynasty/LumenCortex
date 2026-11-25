/*
 * Application window. The title row spans the window (the native traffic lights sit in its lead, see
 * titlebar_darwin.go); below it the global rail, the contextual sidebar, the main column and the
 * right-hand column (the Agents inspector, the IDE's Agent panel) sit side by side. The bottom panel
 * (the terminal) is under the main pane only; the right-hand column runs the full height.
 *
 *   ┌ title row: (traffic lights) [sidebar] [mode] [lead: back/forward] │ tabs   ⟨drag⟩  [actions] ┐
 *   │ rail │ sidebar (resizable)                                          │ main pane    │ right     │
 *   │      │                                                              │ bottom panel │ column    │
 *
 * While the sidebar is docked the lead is as wide as rail + sidebar, so the tabs start over the main
 * pane. Collapse is an animated width change of registered custom properties (shell.css), so the
 * lead, the sidebar slot and the panes move together and nothing remounts.
 * Below its spec's dock width the right-hand column is a drawer (inspector-column.ts), below
 * SIDEBAR_DOCK_MIN the sidebar too, and below COMPACT_MAX the rail moves into the sidebar drawer.
 */
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type MutableRefObject, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { INSPECTOR_WIDTH, SIDEBAR_WIDTH, TERMINAL_HEIGHT, type LayoutPreference } from "../../lib/layout-preference";
import { Drawer } from "../primitives/Drawer";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { useInspectorColumn, type InspectorSpec } from "./inspector-column";
import { InspectorFrame, InspectorViewBox, type KeptInspector } from "./InspectorFrame";
import { ResizeHandle } from "./ResizeHandle";
import { useWindowWidth } from "./useWindowWidth";
import "./shell.css";

export const INSPECTOR_DOCK_MIN = 1240;
/** The IDE's Agent panel docks in narrower windows than the inspector: it is how the IDE talks to agents. */
export const AGENT_PANEL_DOCK_MIN = 1024;
/**
 * The IDE's main pane (the editors) gets narrower than the Agents one before a column gives way, as in
 * VS Code: docked at 1024 beside the narrowest sidebar, the panel leaves the editors 424px.
 */
export const IDE_MAIN_MIN = 400;
export const SIDEBAR_DOCK_MIN = 880;
export const COMPACT_MAX = 640;
const NARROW_MAX = 1100;
const RAIL_W = 52;
/** --pane-gap (tokens.css): the window body's right inset, and the gap before a docked right-hand column. */
const PANE_GAP = 6;
const MAIN_MIN = 460;

export type ShellSize = { compact: boolean; narrow: boolean };

/**
 * What the keymap can do to the window shell; the inspector actions do nothing without an inspector.
 * `revealInspector` shows the right-hand column wherever it lives (docked, or a drawer in a narrow
 * window); `hideInspector` hides it.
 */
export type ShellActions = {
  toggleSidebar(): void;
  toggleInspector(): void;
  revealInspector(): void;
  hideInspector(): void;
  toggleBottom(): void;
  inspectorAvailable: boolean;
};

type Props = {
  labels: AppCopy;
  layout: LayoutPreference;
  onLayoutChange: (layout: LayoutPreference) => void;
  /**
   * Whose layout `layout` is (the workspace in front). When it changes, the sidebar and inspector take
   * their new widths at once: a workspace switch is not a resize (docs/desktop-2.0/LC_DESKTOP_MOTION_SPEC.md §3.2).
   */
  layoutScope?: string;
  /** The activity rail; a function gets whether the sidebar is showing (its views mark themselves only then). */
  rail: ReactNode | ((sidebarOpen: boolean) => ReactNode);
  /** The sidebar's content; a function gets whether the sidebar is showing. */
  sidebar: ReactNode | ((sidebarOpen: boolean) => ReactNode);
  /**
   * Bumped to show a hidden sidebar (unfold the docked one, or open the drawer). Handled after the
   * render it arrives with, so it acts on the layout of the workspace that asked.
   */
  sidebarRevealRequest?: number;
  /** Present when the page has an inspector; the toolbar toggle and ⌘I only exist then. */
  inspector?: ReactNode;
  inspectorSpec?: InspectorSpec;
  /** The other workspace's right-hand column, kept mounted behind this one (InspectorFrame). */
  keptInspector?: KeptInspector;
  inspectorOpen: boolean;
  onInspectorOpenChange: (open: boolean) => void;
  sidebarDrawerOpen: boolean;
  onSidebarDrawerOpenChange: (open: boolean) => void;
  /**
   * The bottom panel (the terminal), full width under the main pane and the inspector. Null until it
   * is first opened, then kept mounted while hidden so a running shell survives; Control+` toggles it.
   */
  bottom?: ReactNode;
  bottomOpen: boolean;
  onBottomOpenChange: (open: boolean) => void;
  bottomLabel: string;
  resizeBottomLabel: string;
  /**
   * The workspace switch, right after the sidebar toggle (DESIGN_DECISIONS.md RC-CHG-03). The lead holds
   * window-scope controls only, so with the sidebar docked it fits over the rail and even the narrowest
   * sidebar, and the workspace's own row (`toolbar`) starts at the main pane's edge. New thread is the
   * "+" after the tabs at every width, not a lead button too (LC-D11).
   */
  modeSwitch?: (size: ShellSize) => ReactNode;
  /** The window's own row; `inspectorShowing` is whether the right-hand column is on screen (docked or a drawer). */
  toolbar: (size: ShellSize, tabs: ReactNode | undefined, inspectorShowing: boolean) => ReactNode;
  children: ReactNode;
  /** Settings sheet, palette and dialogs: inside the window so the window container sizes them. */
  overlays?: ReactNode;
  /** Run started, waiting at a gate, or ended: spoken through the one polite live region. */
  announcement?: string;
  /** The workbench tab strip, in the title row. */
  tabs?: ReactNode;
  /** The page bar of a thread page, above its content; nothing for other tabs. */
  pageBar?: (size: ShellSize) => ReactNode;
  /** Id of the tab the page belongs to; names the tab panel. Without one the content is not a tab panel. */
  panelLabelledBy?: string;
  /** The settings host is the visible page; the route content stays mounted, hidden. */
  overlayPage?: boolean;
  /** Set on every render so the keymap can drive the shell; cleared on unmount. */
  actionsRef?: MutableRefObject<ShellActions | null>;
};

export function AppShell({
  labels,
  layout,
  onLayoutChange,
  layoutScope = "",
  rail,
  sidebar,
  sidebarRevealRequest = 0,
  inspector,
  inspectorSpec,
  keptInspector,
  inspectorOpen: inspectorRequested,
  onInspectorOpenChange,
  sidebarDrawerOpen,
  onSidebarDrawerOpenChange,
  bottom,
  bottomOpen,
  onBottomOpenChange,
  bottomLabel,
  resizeBottomLabel,
  modeSwitch,
  toolbar,
  children,
  overlays,
  announcement,
  tabs,
  pageBar,
  panelLabelledBy,
  actionsRef,
  overlayPage = false,
}: Props) {
  const [ref, width] = useWindowWidth();
  const [resizing, setResizing] = useState(false);
  const [resizingRow, setResizingRow] = useState(false);
  // One commit with transitions off when the layout's owner changes: styles are flushed while the class
  // is on, so the slots take their new widths without a transition, then the class goes. Removing it
  // changes no width, so nothing animates afterwards either.
  const [snapScope, setSnapScope] = useState(layoutScope);
  const snapping = snapScope !== layoutScope;
  useLayoutEffect(() => {
    if (!snapping) return;
    if (ref.current) getComputedStyle(ref.current).getPropertyValue("--sidebar-current");
    setSnapScope(layoutScope);
  }, [snapping, layoutScope]);

  const compact = width < COMPACT_MAX;
  const size: ShellSize = { compact, narrow: width < NARROW_MAX };
  const spec = inspectorSpec ?? { bounds: INSPECTOR_WIDTH, dockMin: INSPECTOR_DOCK_MIN, label: labels.inspector, resizeLabel: labels.resizeInspector };
  const column = useInspectorColumn({
    available: Boolean(inspector), spec, requested: inspectorRequested, onOpenChange: onInspectorOpenChange, width, scope: layoutScope,
  });
  const sidebarDocks = width >= SIDEBAR_DOCK_MIN;
  const sidebarOpen = sidebarDocks ? !layout.sidebarCollapsed : sidebarDrawerOpen;
  const sidebarInline = sidebarDocks && sidebarOpen;
  const inspectorInline = column.inline;

  // The width the panes share: the window less the rail and the body's right inset (none in a compact
  // window). A docked right-hand column brings its own gap. The sidebar gives way before the main pane does.
  const mainMin = spec.mainMin ?? MAIN_MIN;
  const panes = width - RAIL_W - (compact ? 0 : PANE_GAP);
  const inspectorReserved = inspectorInline ? PANE_GAP + layout.inspectorWidth : 0;
  const sidebarMax = Math.max(SIDEBAR_WIDTH.min, Math.min(SIDEBAR_WIDTH.max, panes - inspectorReserved - mainMin));
  const sidebarW = Math.min(layout.sidebarWidth, sidebarMax);
  const inspectorMax = Math.max(spec.bounds.min, Math.min(spec.bounds.max, panes - PANE_GAP - (sidebarInline ? sidebarW : 0) - mainMin));
  const inspectorW = Math.min(layout.inspectorWidth, inspectorMax);
  const kept = keptInspector?.open && width >= keptInspector.spec.dockMin
    ? { ...keptInspector, width: Math.max(keptInspector.spec.bounds.min, Math.min(keptInspector.spec.bounds.max, panes - PANE_GAP - (keptInspector.spec.mainMin ?? MAIN_MIN), keptInspector.width)) }
    : undefined;
  // Docking again dismisses a sidebar drawer. Only the transition matters, so the callback (a new
  // identity every render) is deliberately not a dependency.
  useEffect(() => {
    if (sidebarDocks) onSidebarDrawerOpenChange(false);
  }, [sidebarDocks]);

  const toggleSidebar = () => {
    if (sidebarDocks) onLayoutChange({ ...layout, sidebarCollapsed: !layout.sidebarCollapsed });
    else onSidebarDrawerOpenChange(!sidebarDrawerOpen);
  };
  // Only a new request acts: the value it arrives with on mount, or after a remount, is not one.
  const revealSeen = useRef(sidebarRevealRequest);
  useEffect(() => {
    if (revealSeen.current === sidebarRevealRequest) return;
    revealSeen.current = sidebarRevealRequest;
    if (sidebarDocks) {
      if (layout.sidebarCollapsed) onLayoutChange({ ...layout, sidebarCollapsed: false });
    } else if (!sidebarDrawerOpen) {
      onSidebarDrawerOpenChange(true);
    }
  }, [sidebarRevealRequest]);

  useEffect(() => {
    if (!actionsRef) return;
    actionsRef.current = {
      toggleSidebar,
      toggleInspector: () => column.setShowing(!column.showing),
      revealInspector: () => column.setShowing(true),
      hideInspector: () => column.setShowing(false),
      toggleBottom: () => onBottomOpenChange(!bottomOpen),
      inspectorAvailable: Boolean(inspector),
    };
  });
  useEffect(() => () => {
    if (actionsRef) actionsRef.current = null;
  }, [actionsRef]);

  const style = {
    "--sidebar-current": `${sidebarInline ? sidebarW : 0}px`,
    "--sidebar-w": `${sidebarW}px`,
    "--inspector-current": `${inspectorInline ? inspectorW : 0}px`,
    "--inspector-w": `${inspectorW}px`,
    "--terminal-h": `${layout.terminalHeight}px`,
  } as CSSProperties;

  const classes = [
    "lc-window",
    sidebarInline ? "has-sidebar" : "no-sidebar",
    inspectorInline ? "has-inspector" : "",
    compact ? "is-compact" : "",
    resizing ? "is-resizing" : "",
    resizingRow ? "is-resizing-row" : "",
    snapping ? "is-snapping" : "",
  ].filter(Boolean).join(" ");
  const railNode = typeof rail === "function" ? rail(sidebarOpen) : rail;
  const sidebarNode = typeof sidebar === "function" ? sidebar(sidebarOpen) : sidebar;

  return (
    <div ref={ref} className={classes} style={style}>
      <header className="toolbar drag-region">
        <div className="toolbar-lead">
          <IconButton
            icon={<Icon name="sidebar" />}
            label={`${labels.toggleSidebar} ⌘B`}
            active={sidebarOpen && !sidebarInline}
            aria-keyshortcuts="Meta+B Control+B"
            onClick={toggleSidebar}
          />
          {modeSwitch?.(size)}
        </div>
        {toolbar(size, tabs, column.showing)}
      </header>

      <div className="window-body">
        {!compact && railNode}
        {sidebarDocks && (
          <div className="sidebar-slot" aria-hidden={!sidebarInline}>
            <div className="sidebar-frame">{sidebarNode}</div>
            {sidebarInline && (
              <ResizeHandle
                side="end"
                width={sidebarW}
                min={SIDEBAR_WIDTH.min}
                max={sidebarMax}
                initial={SIDEBAR_WIDTH.initial}
                label={labels.resizeSidebar}
                onResize={(sidebarWidth) => onLayoutChange({ ...layout, sidebarWidth })}
                onCollapse={() => onLayoutChange({ ...layout, sidebarCollapsed: true })}
                onDragChange={setResizing}
              />
            )}
          </div>
        )}

        <div className="work-area">
          <div className="work-main">
            <main className="sheet main-pane">
              {pageBar?.(size)}
              <div className="main-content" id="workbench-panel" role={panelLabelledBy ? "tabpanel" : undefined} aria-labelledby={panelLabelledBy}>
                <div id="workbench-settings-host" className="settings-host" hidden={!overlayPage} />
                <div className="route-content" hidden={overlayPage}>{children}</div>
              </div>
            </main>
            {bottom != null && (
              <section className="bottom-dock" hidden={!bottomOpen} aria-label={bottomLabel}>
                {bottomOpen && (
                  <ResizeHandle
                    side="top"
                    width={layout.terminalHeight}
                    min={TERMINAL_HEIGHT.min}
                    max={TERMINAL_HEIGHT.max}
                    initial={TERMINAL_HEIGHT.initial}
                    label={resizeBottomLabel}
                    onResize={(terminalHeight) => onLayoutChange({ ...layout, terminalHeight })}
                    onDragChange={setResizingRow}
                  />
                )}
                <div className="sheet bottom-pane">{bottom}</div>
              </section>
            )}
          </div>

          <div className="inspector-slot" aria-hidden={!inspectorInline}>
            {inspectorInline && (
              <ResizeHandle
                side="start"
                width={inspectorW}
                min={spec.bounds.min}
                max={inspectorMax}
                initial={spec.bounds.initial}
                label={spec.resizeLabel}
                onResize={(inspectorWidth) => onLayoutChange({ ...layout, inspectorWidth })}
                onCollapse={() => onInspectorOpenChange(false)}
                onDragChange={setResizing}
              />
            )}
            <InspectorFrame front={inspectorInline ? { mode: layoutScope, node: inspector } : undefined} kept={kept} />
          </div>
        </div>

        <Drawer
          open={!sidebarDocks && sidebarOpen}
          side="left"
          label={labels.sidebar}
          closeLabel={labels.close}
          onOpenChange={onSidebarDrawerOpenChange}
        >
          {compact && railNode}
          {sidebarNode}
        </Drawer>
        <Drawer
          open={column.drawerOpen}
          side="right"
          label={spec.label}
          closeLabel={labels.close}
          onOpenChange={column.setShowing}
        >
          <InspectorViewBox mode={layoutScope}>{inspector}</InspectorViewBox>
        </Drawer>
      </div>
      {overlays}
      <div className="sr-only" role="status" aria-live="polite">{announcement}</div>
    </div>
  );
}

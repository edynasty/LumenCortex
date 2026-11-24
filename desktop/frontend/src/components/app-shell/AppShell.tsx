/*
 * Application window. One unified toolbar spans the window (the native traffic lights sit in its
 * lead, see main.go TitleBarHiddenInset); below it the global rail, the contextual sidebar, the
 * main pane and the inspector sit side by side.
 *
 *   ┌ toolbar: (traffic lights) [sidebar]  │ title · runtime            [actions] [inspector] ┐
 *   │ rail │ sidebar (resizable)           │ main pane (glass sheet)    │ inspector (sheet)    │
 *
 * Collapse is an animated width change of registered custom properties (shell.css), so the
 * toolbar lead, the sidebar slot and the panes move together and nothing remounts.
 * Below INSPECTOR_DOCK_MIN the inspector is a drawer, below SIDEBAR_DOCK_MIN the sidebar too,
 * and below COMPACT_MAX the rail moves into the sidebar drawer.
 */
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { INSPECTOR_WIDTH, SIDEBAR_WIDTH, TERMINAL_HEIGHT, type LayoutPreference } from "../../lib/layout-preference";
import { onMenuCommand } from "../../lib/bridge";
import { menuOwnsKey } from "../../lib/native-menu";
import { Drawer } from "../primitives/Drawer";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { ResizeHandle } from "./ResizeHandle";
import "./shell.css";

export const INSPECTOR_DOCK_MIN = 1240;
export const SIDEBAR_DOCK_MIN = 880;
export const COMPACT_MAX = 640;
const NARROW_MAX = 1100;
const RAIL_W = 52;
const MAIN_MIN = 460;

export type ShellSize = { compact: boolean; narrow: boolean };

type Props = {
  labels: AppCopy;
  layout: LayoutPreference;
  onLayoutChange: (layout: LayoutPreference) => void;
  rail: ReactNode;
  sidebar: ReactNode;
  /** Present when the page has an inspector; the toolbar toggle and ⌘I only exist then. */
  inspector?: ReactNode;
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
  /** Shown in the toolbar lead while the sidebar (and its New thread row) is hidden. */
  onNewThread?: () => void;
  toolbar: (size: ShellSize) => ReactNode;
  children: ReactNode;
  /** Settings sheet, palette and dialogs: inside the window so the window container sizes them. */
  overlays?: ReactNode;
  /** Run started, waiting at a gate, or ended: spoken through the one polite live region. */
  announcement?: string;
  /** The workbench tab strip, above the page. */
  tabs?: ReactNode;
  /** Id of the tab the page belongs to; names the tab panel. */
  panelLabelledBy?: string;
};

function useWindowWidth() {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(() => (typeof window === "undefined" ? 1440 : window.innerWidth));
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
}

export function AppShell({
  labels,
  layout,
  onLayoutChange,
  rail,
  sidebar,
  inspector,
  inspectorOpen: inspectorRequested,
  onInspectorOpenChange,
  sidebarDrawerOpen,
  onSidebarDrawerOpenChange,
  bottom,
  bottomOpen,
  onBottomOpenChange,
  bottomLabel,
  resizeBottomLabel,
  onNewThread,
  toolbar,
  children,
  overlays,
  announcement,
  tabs,
  panelLabelledBy,
}: Props) {
  const [ref, width] = useWindowWidth();
  const [resizing, setResizing] = useState(false);
  const [resizingRow, setResizingRow] = useState(false);

  const compact = width < COMPACT_MAX;
  const size: ShellSize = { compact, narrow: width < NARROW_MAX };
  const sidebarDocks = width >= SIDEBAR_DOCK_MIN;
  const inspectorDocks = width >= INSPECTOR_DOCK_MIN;
  const inspectorOpen = inspectorRequested && Boolean(inspector);
  const sidebarOpen = sidebarDocks ? !layout.sidebarCollapsed : sidebarDrawerOpen;
  const sidebarInline = sidebarDocks && sidebarOpen;
  const inspectorInline = inspectorDocks && inspectorOpen;

  // The sidebar gives way before the main pane does.
  const inspectorReserved = inspectorInline ? layout.inspectorWidth : 0;
  const sidebarMax = Math.max(SIDEBAR_WIDTH.min, Math.min(SIDEBAR_WIDTH.max, width - RAIL_W - inspectorReserved - MAIN_MIN));
  const sidebarW = Math.min(layout.sidebarWidth, sidebarMax);
  const inspectorMax = Math.max(INSPECTOR_WIDTH.min, Math.min(INSPECTOR_WIDTH.max, width - RAIL_W - (sidebarInline ? sidebarW : 0) - MAIN_MIN));
  const inspectorW = Math.min(layout.inspectorWidth, inspectorMax);
  // Leaving the docked range closes the inspector rather than covering the content with a drawer,
  // and docking again dismisses a sidebar drawer. Only the transitions matter, so the callbacks
  // (new identities every render) are deliberately not dependencies.
  useEffect(() => {
    if (!inspectorDocks) onInspectorOpenChange(false);
  }, [inspectorDocks]);
  useEffect(() => {
    if (sidebarDocks) onSidebarDrawerOpenChange(false);
  }, [sidebarDocks]);

  const toggleSidebar = () => {
    if (sidebarDocks) onLayoutChange({ ...layout, sidebarCollapsed: !layout.sidebarCollapsed });
    else onSidebarDrawerOpenChange(!sidebarDrawerOpen);
  };

  const stateRef = useRef({ toggleSidebar, inspectorAvailable: Boolean(inspector), inspectorOpen, onInspectorOpenChange, bottomOpen, onBottomOpenChange });
  stateRef.current = { toggleSidebar, inspectorAvailable: Boolean(inspector), inspectorOpen, onInspectorOpenChange, bottomOpen, onBottomOpenChange };
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey) return;
      const key = event.key.toLowerCase();
      if (menuOwnsKey(key)) return;
      const current = stateRef.current;
      if (key === "b") {
        event.preventDefault();
        current.toggleSidebar();
      } else if (key === "i" && current.inspectorAvailable) {
        event.preventDefault();
        current.onInspectorOpenChange(!current.inspectorOpen);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
  // Control+` toggles the terminal, as in VS Code. It is a capture listener so it runs before
  // xterm's own key handling: a focused terminal would otherwise send the key to the shell.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
      if (event.key !== "`" && event.code !== "Backquote") return;
      event.preventDefault();
      event.stopPropagation();
      stateRef.current.onBottomOpenChange(!stateRef.current.bottomOpen);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, []);
  useEffect(() => onMenuCommand((command) => {
    if (command === "toggle-sidebar") stateRef.current.toggleSidebar();
  }), []);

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
  ].filter(Boolean).join(" ");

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
          {!sidebarInline && onNewThread && (
            <IconButton icon={<Icon name="newThread" />} label={`${labels.newTask} ⌘N`} onClick={onNewThread} />
          )}
        </div>
        {toolbar(size)}
      </header>

      <div className="window-body">
        {!compact && rail}
        {sidebarDocks && (
          <div className="sidebar-slot" aria-hidden={!sidebarInline}>
            <div className="sidebar-frame">{sidebar}</div>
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
          <div className="work-top">
            <main className="sheet main-pane">
              {tabs}
              <div className="main-content" id="workbench-panel" role="tabpanel" aria-labelledby={panelLabelledBy}>
                {children}
              </div>
            </main>

            <div className="inspector-slot" aria-hidden={!inspectorInline}>
              {inspectorInline && (
                <>
                  <ResizeHandle
                    side="start"
                    width={inspectorW}
                    min={INSPECTOR_WIDTH.min}
                    max={inspectorMax}
                    initial={INSPECTOR_WIDTH.initial}
                    label={labels.resizeInspector}
                    onResize={(inspectorWidth) => onLayoutChange({ ...layout, inspectorWidth })}
                    onCollapse={() => onInspectorOpenChange(false)}
                    onDragChange={setResizing}
                  />
                  <div className="inspector-frame">{inspector}</div>
                </>
              )}
            </div>
          </div>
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

        <Drawer
          open={!sidebarDocks && sidebarOpen}
          side="left"
          label={labels.sidebar}
          closeLabel={labels.close}
          onOpenChange={onSidebarDrawerOpenChange}
        >
          {compact && rail}
          {sidebar}
        </Drawer>
        <Drawer
          open={!inspectorDocks && inspectorOpen}
          side="right"
          label={labels.inspector}
          closeLabel={labels.close}
          onOpenChange={onInspectorOpenChange}
        >
          {inspector}
        </Drawer>
      </div>
      {overlays}
      <div className="sr-only" role="status" aria-live="polite">{announcement}</div>
    </div>
  );
}

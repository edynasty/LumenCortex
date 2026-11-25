/*
 * The window's right-hand column (AppShell): the Agents inspector or the IDE's Agent panel. It docks
 * from its spec's `dockMin`; below that it is a drawer over the content.
 */
import { useEffect, useState } from "react";

/**
 * The right-hand column's width range, the window width it docks from, and its names. Each workspace
 * has its own: the Agents inspector (the default) and the IDE's Agent panel.
 */
export type InspectorSpec = {
  bounds: { min: number; max: number; initial: number };
  dockMin: number;
  label: string;
  resizeLabel: string;
  /**
   * The open state is a remembered preference for the docked column, as the sidebar's is: below
   * `dockMin` the column is a drawer with a state of its own, open only when asked for and closed when
   * the window docks again or another workspace comes forward, and the preference is left alone.
   * Without it (the Agents inspector) leaving the docked range closes the column.
   */
  remembered?: boolean;
  /**
   * The narrowest the workspace's main pane gets, beside this column or a widened sidebar: the
   * workspace's own minimum. Without it, AppShell's default (the Agents thread and its composer).
   */
  mainMin?: number;
};

type Input = {
  /** The workspace in front has a right-hand column. */
  available: boolean;
  spec: InspectorSpec;
  /** The open state the workspace keeps; for a remembered column, its docked preference. */
  requested: boolean;
  onOpenChange: (open: boolean) => void;
  width: number;
  /** Whose column it is: the workspace in front (AppShell's layout scope). */
  scope: string;
};

export function useInspectorColumn({ available, spec, requested, onOpenChange, width, scope }: Input) {
  const remembered = spec.remembered === true;
  const docks = width >= spec.dockMin;
  const open = requested && available;
  // A remembered column's drawer belongs to the workspace that opened it, so it never shows over
  // another workspace's content.
  const [drawerScope, setDrawerScope] = useState<string | null>(null);
  const inline = docks && open;
  const drawerOpen = !docks && available && (remembered ? drawerScope === scope : open);

  // Leaving the docked range closes the column rather than covering the content with a drawer, and a
  // workspace coming forward in a window too narrow for its column closes it too: a mode switch never
  // opens a drawer. A remembered column keeps its preference; only its drawer closes. Only the
  // transitions matter, so the callback (a new identity every render) is deliberately not a dependency.
  useEffect(() => {
    if (remembered) setDrawerScope(null);
    else if (!docks) onOpenChange(false);
  }, [docks, scope]);

  // A remembered column in a narrow window is its drawer; everywhere else the column is the open state.
  const setShowing = (show: boolean) => {
    if (!available) return;
    if (remembered && !docks) setDrawerScope(show ? scope : null);
    else if (show !== open) onOpenChange(show);
  };
  return { docks, inline, drawerOpen, showing: inline || drawerOpen, setShowing };
}

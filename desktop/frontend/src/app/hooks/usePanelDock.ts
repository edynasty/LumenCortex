import { useRef, useState } from "react";
import type { WorkbenchMode } from "../../workbench/store/types";

/** The bottom panel's views: the terminal in both workspaces, the Debug Console in the IDE only. */
export type PanelView = "terminal" | "console";

/**
 * The window's bottom panel. There is one terminal per window: mounted the first time it is shown, then
 * kept (hidden while its panel is closed or another view is in front), so closing the panel or changing
 * workspace never kills a running command, and opening only the Debug Console starts no shell
 * (module-4-debug DESIGN §3.12). The IDE's panel has two views, the terminal and the Debug Console, and
 * remembers which is in front; the Agents panel only has the terminal. Each workspace remembers whether
 * its panel is open (DESIGN_DECISIONS.md RC-KEEP-01). Showing a view moves the keyboard into it
 * (terminalFocus / consoleFocus); a workspace switch that reveals it does not. Closing returns focus to
 * where it was before the panel opened.
 */
export function usePanelDock(mode: WorkbenchMode) {
  const [open, setOpenState] = useState<Record<WorkbenchMode, boolean>>({ agents: false, ide: false });
  const [ideView, setIdeView] = useState<PanelView>("terminal");
  const [terminalMounted, setTerminalMounted] = useState(false);
  const [consoleMounted, setConsoleMounted] = useState(false);
  const [focus, setFocus] = useState<Record<PanelView, number>>({ terminal: 0, console: 0 });
  // Per workspace, like the open state: each closes its own panel back to where it opened it.
  const focusBefore = useRef<Partial<Record<WorkbenchMode, HTMLElement>>>({});
  const shown: PanelView = mode === "ide" ? ideView : "terminal";

  const reveal = (target: WorkbenchMode, view: PanelView) => {
    // Only when the panel opens: a second request while it is open must not remember a spot inside it.
    if (!open[target]) {
      const active = document.activeElement;
      focusBefore.current[target] = active instanceof HTMLElement && active !== document.body ? active : undefined;
    }
    if (view === "terminal") setTerminalMounted(true);
    else setConsoleMounted(true);
    setFocus((current) => ({ ...current, [view]: current[view] + 1 }));
    setOpenState((state) => (state[target] ? state : { ...state, [target]: true }));
  };

  const close = (target: WorkbenchMode) => {
    const back = focusBefore.current[target];
    focusBefore.current[target] = undefined;
    if (back?.isConnected) requestAnimationFrame(() => back.focus());
    setOpenState((state) => (state[target] ? { ...state, [target]: false } : state));
  };

  /** The IDE's panel on a view; the console is the IDE's, so this sets the IDE's panel from either workspace. */
  const show = (view: PanelView) => {
    setIdeView(view);
    reveal("ide", view);
  };

  return {
    open: open[mode],
    shown,
    /** Something has been shown: the panel has content to keep mounted. */
    mounted: terminalMounted || consoleMounted,
    terminalMounted,
    consoleMounted,
    terminalFocus: focus.terminal,
    consoleFocus: focus.console,
    /** ⌘J and the panel's close button: the panel in front, on the view it last showed. */
    setOpen: (next: boolean) => (next ? reveal(mode, shown) : close(mode)),
    show,
    /** ⌃` (VS Code's Toggle Terminal): closes the terminal in front, else shows it. */
    toggleTerminal: () => {
      if (open[mode] && shown === "terminal") close(mode);
      else if (mode === "ide") show("terminal");
      else reveal(mode, "terminal");
    },
    /** ⇧⌘Y (VS Code's Toggle Debug Console): the IDE's panel on the console, or closed when it shows. */
    toggleConsole: () => {
      if (mode === "ide" && open.ide && ideView === "console") close("ide");
      else show("console");
    },
  };
}

export type PanelDock = ReturnType<typeof usePanelDock>;

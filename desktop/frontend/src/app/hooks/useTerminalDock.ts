import { useRef, useState } from "react";
import type { WorkbenchMode } from "../../workbench/store/types";

/**
 * The bottom panel's terminal. There is one per window: mounted on first open, then kept (hidden while
 * its panel is closed), so closing the panel or changing workspace never kills a running command.
 * Each workspace remembers whether its panel is open (DESIGN_DECISIONS.md RC-KEEP-01), so the IDE can
 * keep the terminal up while the Agents workspace does not. Opening moves the keyboard into the
 * terminal (focusRequest); a workspace switch that reveals it does not. Closing returns focus to where
 * it was before opening.
 */
export function useTerminalDock(mode: WorkbenchMode) {
  const [open, setOpenState] = useState<Record<WorkbenchMode, boolean>>({ agents: false, ide: false });
  const [mounted, setMounted] = useState(false);
  const [focusRequest, setFocusRequest] = useState(0);
  // Per workspace, like the open state: each closes its own panel back to where it opened it.
  const focusBefore = useRef<Partial<Record<WorkbenchMode, HTMLElement>>>({});

  const setOpen = (next: boolean) => {
    if (next) {
      const active = document.activeElement;
      focusBefore.current[mode] = active instanceof HTMLElement && active !== document.body ? active : undefined;
      setMounted(true);
      setFocusRequest((value) => value + 1);
    } else {
      const back = focusBefore.current[mode];
      focusBefore.current[mode] = undefined;
      if (back?.isConnected) requestAnimationFrame(() => back.focus());
    }
    setOpenState((state) => (state[mode] === next ? state : { ...state, [mode]: next }));
  };

  return { open: open[mode], mounted, focusRequest, setOpen };
}

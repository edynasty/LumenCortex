/*
 * Keyboard continuity across the two workspaces (docs/desktop-2.0/module-1-shell/DESIGN.md §6.4).
 * Each workspace remembers the element that last had focus inside it (ModeStack marks the views):
 * what focusin reported, and what is focused at the moment the workspace goes away, which also covers
 * focus that arrived before the listener did (the composer's autofocus on the first paint).
 * A switch that strands the caret (it was in the workspace going away, or in a panel the new
 * workspace keeps closed) returns it to where it last was in the workspace coming forward, else to
 * that workspace's main pane. A switch made on the mode switch itself leaves focus on the switch.
 */
import { useEffect, useLayoutEffect, useRef } from "react";
import type { WorkbenchMode } from "../store/types";

function isMode(value: string | undefined): value is WorkbenchMode {
  return value === "agents" || value === "ide";
}

export function useModeFocus(mode: WorkbenchMode): void {
  const last = useRef<Partial<Record<WorkbenchMode, HTMLElement>>>({});
  const previous = useRef(mode);

  useEffect(() => {
    const onFocusIn = (event: FocusEvent) => {
      if (!(event.target instanceof HTMLElement)) return;
      const which = event.target.closest<HTMLElement>("[data-mode-view]")?.dataset.modeView;
      if (isMode(which)) last.current[which] = event.target;
    };
    document.addEventListener("focusin", onFocusIn);
    return () => document.removeEventListener("focusin", onFocusIn);
  }, []);

  useLayoutEffect(() => {
    const from = previous.current;
    if (from === mode) return;
    previous.current = mode;
    const active = document.activeElement;
    if (active instanceof HTMLElement && active.closest(`[data-mode-view="${from}"]`)) last.current[from] = active;
    const stranded = !active || active === document.body
      || active.closest(`[data-mode-view="${from}"]`) !== null
      || active.closest("[hidden]") !== null;
    if (!stranded) return;
    const remembered = last.current[mode];
    // Only a place still on screen: a folded side bar (AppShell marks its slot aria-hidden) keeps its
    // elements focusable through the fold's transition, and focus there would be lost a moment later.
    const shown = remembered?.isConnected && remembered.closest(`[data-mode-view="${mode}"]`)
      && !remembered.closest('[aria-hidden="true"], [hidden], [inert]');
    if (remembered && shown) {
      remembered.focus({ preventScroll: true });
      if (document.activeElement === remembered) return;
    }
    document.querySelector<HTMLElement>(`[data-mode-view="${mode}"][data-mode-main]`)?.focus({ preventScroll: true });
  }, [mode]);
}

import { useEffect, useState, type RefObject } from "react";
import type { SettingEntry } from "./settings-registry";
import type { SettingsPane } from "./SettingsView";

const FOCUSABLE = 'input:not([disabled]), textarea:not([disabled]), select:not([disabled]), button:not([disabled]), [tabindex]:not([tabindex="-1"])';
/** How long a located item stays marked: its 1.2s fade, or the static wash under reduced motion. */
export const LOCATE_MS = 1500;
/** Frames to wait for an item whose pane is still reading what it shows (a catalog, Core's limits). */
const MAX_FRAMES = 12;

function locate(target: HTMLElement) {
  const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
  target.scrollIntoView?.({ block: "center", behavior: reduced ? "auto" : "smooth" });
  const control = target.matches(FOCUSABLE) ? target : target.querySelector<HTMLElement>(FOCUSABLE);
  if (control) {
    control.focus({ preventScroll: true });
  } else {
    target.tabIndex = -1;
    target.focus({ preventScroll: true });
  }
  // An attribute, not a class: React leaves attributes it never set alone when the item re-renders.
  target.setAttribute("data-located", "");
  window.setTimeout(() => target.removeAttribute("data-located"), LOCATE_MS);
}

/**
 * Opens a search result (module-1-shell DESIGN §7.7): once its pane shows, the item scrolls into view,
 * is marked for a moment and takes the focus. A result that is a whole pane, or an item that has not
 * rendered within a few frames, puts the focus on the pane's title at the top instead.
 */
export function useSettingsReveal(input: {
  pane: SettingsPane;
  scroll: RefObject<HTMLElement | null>;
  title: RefObject<HTMLElement | null>;
  onPaneChange: (pane: SettingsPane) => void;
}): (entry: SettingEntry) => void {
  const [pending, setPending] = useState<SettingEntry | null>(null);
  const { pane, scroll, title } = input;

  useEffect(() => {
    if (!pending || pending.pane !== pane) return;
    let frame = 0;
    let frames = 0;
    const step = () => {
      const target = pending.anchor ? scroll.current?.querySelector<HTMLElement>(`[data-setting="${pending.anchor}"]`) : null;
      if (!target && pending.anchor && frames++ < MAX_FRAMES) {
        frame = requestAnimationFrame(step);
        return;
      }
      setPending(null);
      if (target) {
        locate(target);
        return;
      }
      if (scroll.current) scroll.current.scrollTop = 0;
      title.current?.focus();
    };
    frame = requestAnimationFrame(step);
    return () => cancelAnimationFrame(frame);
  }, [pending, pane, scroll, title]);

  return (entry) => {
    setPending(entry);
    if (entry.pane !== pane) input.onPaneChange(entry.pane);
  };
}

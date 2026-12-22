import { useEffect, useRef } from "react";

/**
 * Light dismiss for a transient surface (popover, menu; module-1-shell DESIGN §8.3): while `open`, a
 * press outside it closes it, and so does the keyboard focus moving outside it by any route (`F6`, a
 * shortcut that focuses another area, Tab past its end). The focus stays where it went. Leaving the
 * window does not close it: no element gains focus then, and coming back refocuses the one inside.
 * `inside` decides what counts as the surface (its trigger too, when the trigger toggles it itself).
 */
export function useLightDismiss(open: boolean, inside: (node: Node) => boolean, onDismiss: () => void) {
  const insideRef = useRef(inside);
  insideRef.current = inside;
  const dismissRef = useRef(onDismiss);
  dismissRef.current = onDismiss;

  useEffect(() => {
    if (!open) return;
    const onOutside = (event: Event) => {
      if (event.target instanceof Node && insideRef.current(event.target)) return;
      dismissRef.current();
    };
    document.addEventListener("pointerdown", onOutside);
    document.addEventListener("focusin", onOutside);
    return () => {
      document.removeEventListener("pointerdown", onOutside);
      document.removeEventListener("focusin", onOutside);
    };
  }, [open]);
}

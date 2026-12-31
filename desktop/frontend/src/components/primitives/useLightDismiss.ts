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
    let pressed: Node | null = null;
    const release = () => { pressed = null; };
    const onPress = (event: PointerEvent) => {
      pressed = event.target instanceof Node && insideRef.current(event.target) ? event.target : null;
      if (!pressed) dismissRef.current();
    };
    const onFocus = (event: FocusEvent) => {
      const target = event.target;
      // WebKit focuses the nearest focusable ancestor (e.g. the main pane) on
      // mouse-down over a button. Dismissing at that point loses the pending click.
      const ancestor = pressed && target instanceof HTMLElement && target.tabIndex < 0 && target.contains(pressed);
      release();
      if (!ancestor && !(target instanceof Node && insideRef.current(target))) dismissRef.current();
    };
    document.addEventListener("pointerdown", onPress);
    document.addEventListener("pointerup", release, true);
    document.addEventListener("pointercancel", release, true);
    document.addEventListener("focusin", onFocus);
    window.addEventListener("blur", release);
    return () => {
      document.removeEventListener("pointerdown", onPress);
      document.removeEventListener("pointerup", release, true);
      document.removeEventListener("pointercancel", release, true);
      document.removeEventListener("focusin", onFocus);
      window.removeEventListener("blur", release);
    };
  }, [open]);
}

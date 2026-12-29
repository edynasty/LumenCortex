import { useEffect, useState } from "react";

/** A duration token in ms, so reduced motion (1ms) and the CSS agree. */
function tokenMs(token: string): number {
  const raw = getComputedStyle(document.documentElement).getPropertyValue(token).trim();
  const value = parseFloat(raw);
  if (Number.isNaN(value)) return 120;
  return raw.endsWith("ms") ? value : value * 1000;
}

/** A layer on its way out: seen for one more moment, and out of reach. */
const LEAVING = { "data-state": "closed", "aria-hidden": true, inert: "" } as const;
const SHOWN = { "data-state": "open" } as const;

/**
 * Keeps a dismissed layer (dialog, drawer, menu, toast, fold) mounted for its exit motion.
 *
 * `present` is false only after the exit has played; `state` drives `data-state` so CSS can run the
 * enter and exit animations. Reopening during the exit cancels it. Callers pass the real `open` to
 * focus handling so focus returns and Escape stops the moment the layer is dismissed, not after.
 * `layer` is that state for an element that is nothing but the layer: spread on it, a layer that leaves
 * is gone for the pointer, the keyboard and assistive technology at once.
 */
export function usePresence(open: boolean, exit: "--dur-fast" | "--dur-base" = "--dur-fast") {
  const [lingering, setLingering] = useState(open);
  // Adjusting state while rendering is the supported way to derive "mounted" from a prop change.
  if (open && !lingering) setLingering(true);

  useEffect(() => {
    if (open || !lingering) return;
    const timer = window.setTimeout(() => setLingering(false), tokenMs(exit));
    return () => window.clearTimeout(timer);
  }, [open, lingering, exit]);

  return { present: open || lingering, state: open ? ("open" as const) : ("closed" as const), layer: open ? SHOWN : LEAVING };
}

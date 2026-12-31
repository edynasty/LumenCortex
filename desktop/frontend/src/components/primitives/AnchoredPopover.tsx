import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useLightDismiss } from "./useLightDismiss";
import { usePresence } from "./usePresence";

export type PopoverPlacement = "below-start" | "below-center" | "below-end" | "above-start" | "above-end";

/**
 * Popover anchored to its parent `.popover-anchor` (position: relative). Closes on Escape, on a press
 * outside the anchor and when the focus leaves it. The trigger lives in the anchor and owns aria-expanded.
 */
export function AnchoredPopover({ open, onClose, placement = "below-start", label, className = "", children }: {
  open: boolean;
  onClose: () => void;
  placement?: PopoverPlacement;
  label: string;
  className?: string;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const { present, layer } = usePresence(open);

  const [flipped, setFlipped] = useState(false);
  // A composer can be at the top of a scrolling home page, in a split pane or at the foot of a thread.
  // Fit before focusing the search field, otherwise WebKit scrolls the page to a clipped menu.
  useLayoutEffect(() => {
    const panel = ref.current;
    const anchor = panel?.parentElement;
    const pane = anchor?.closest(".new-thread, .thread-view");
    if (!open || !panel || !anchor || !pane?.clientHeight || !anchor.closest(".composer")) return;
    // Once a menu has moved to the roomier side, shorter search results must not
    // move its controls across the trigger. Reconsider when the anchor moves.
    let needed = 0;
    let previousRoom: number | undefined;
    const fit = () => {
      const edge = pane.getBoundingClientRect();
      const chip = anchor.getBoundingClientRect();
      const width = panel.offsetWidth;
      const start = placement.endsWith("end") ? chip.right - width : chip.left;
      const left = Math.max(edge.left + 8, Math.min(start, edge.right - width - 8));
      panel.style.translate = `${left - start}px 0`;
      const above = chip.top - Math.max(edge.top, 0) - 16;
      const below = Math.min(edge.bottom, window.innerHeight) - chip.bottom - 16;
      const preferAbove = placement.startsWith("above");
      const room = preferAbove ? above : below;
      needed = Math.max(previousRoom === room ? needed : 0, panel.scrollHeight, panel.offsetHeight);
      previousRoom = room;
      const flip = room < needed && room < (preferAbove ? below : above);
      setFlipped(flip);
      panel.style.setProperty("--popover-room", `${Math.max(0, flip ? Math.max(above, below) : room)}px`);
    };
    fit();
    const resize = new ResizeObserver(fit);
    resize.observe(pane);
    resize.observe(anchor);
    // Switching between the effort list and slider, or loading statistics, changes the panel alone.
    resize.observe(panel);
    pane.addEventListener("scroll", fit);
    return () => {
      resize.disconnect();
      pane.removeEventListener("scroll", fit);
    };
  }, [open, placement]);

  useLightDismiss(open, (node) => {
    const anchor = ref.current?.parentElement;
    return !anchor || anchor.contains(node);
  }, () => closeRef.current());

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      closeRef.current();
    };
    document.addEventListener("keydown", onKeyDown, true);
    return () => document.removeEventListener("keydown", onKeyDown, true);
  }, [open]);

  if (!present) return null;
  const side = flipped ? placement.replace(/^(above|below)/, (from) => from === "above" ? "below" : "above") : placement;
  return (
    <div {...layer} ref={ref} role="dialog" aria-label={label} className={`popover popover-${side} ${className}`.trim()}>
      {children}
    </div>
  );
}

import { useEffect, useRef, type ReactNode } from "react";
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
  return (
    <div {...layer} ref={ref} role="dialog" aria-label={label} className={`popover popover-${placement} ${className}`.trim()}>
      {children}
    </div>
  );
}

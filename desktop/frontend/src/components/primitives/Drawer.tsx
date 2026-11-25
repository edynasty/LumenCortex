import { useRef, useState, type ReactNode } from "react";
import { useFocusTrap } from "./useFocusTrap";
import { usePresence } from "./usePresence";

type Props = {
  open: boolean;
  side?: "left" | "right";
  label: string;
  closeLabel?: string;
  className?: string;
  /**
   * Once shown, stay mounted while closed (hidden and inert) instead of unmounting after the exit,
   * so what was typed or opened inside survives closing and reopening (the narrow-window sidebar).
   */
  keepMounted?: boolean;
  children: ReactNode;
  onOpenChange: (open: boolean) => void;
};

/** Sidebar / inspector as a glass drawer over a scrim on narrow windows. */
export function Drawer({ open, side = "right", label, closeLabel = `Close ${label}`, className = "", keepMounted = false, children, onOpenChange }: Props) {
  const drawerRef = useRef<HTMLElement>(null);
  const { present, state } = usePresence(open);
  const [shown, setShown] = useState(open);
  if (open && !shown) setShown(true);
  useFocusTrap(drawerRef, open, () => onOpenChange(false));

  const kept = keepMounted && shown;
  if (!present && !kept) return null;
  // While the exit plays the layer is inert and ignores the pointer, so a second press cannot reopen it;
  // after it, a kept drawer is also hidden: out of the layout and of the accessibility tree.
  const dismissed = open ? {} : { inert: "" };
  return (
    <>
      {present && <button className="scrim" type="button" tabIndex={-1} data-state={state} {...dismissed} aria-label={closeLabel} onClick={() => onOpenChange(false)} />}
      {/* Focus is trapped while open, so assistive tech gets modal dialog semantics. */}
      <aside ref={drawerRef} className={`drawer drawer-${side === "left" ? "start" : "end"} ${className}`.trim()} data-state={state} {...dismissed} hidden={!present} role="dialog" aria-modal="true" aria-label={label}>
        {children}
      </aside>
    </>
  );
}

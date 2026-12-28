import { ReactNode, type KeyboardEvent as ReactKeyboardEvent, type RefObject, useEffect, useRef } from "react";
import { useLightDismiss } from "./useLightDismiss";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  trigger: ReactNode;
  children: ReactNode;
  ariaLabel: string;
  triggerClassName?: string;
  contentClassName?: string;
  disabled?: boolean;
  placement?: "top" | "bottom";
  triggerRef?: RefObject<HTMLButtonElement>;
  onTriggerKeyDown?: (event: ReactKeyboardEvent<HTMLButtonElement>) => void;
};

export function Popover({
  open,
  onOpenChange,
  trigger,
  children,
  ariaLabel,
  triggerClassName = "",
  contentClassName = "",
  disabled = false,
  placement = "top",
  triggerRef,
  onTriggerKeyDown,
}: Props) {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const internalTriggerRef = useRef<HTMLButtonElement>(null);
  const activeTriggerRef = triggerRef || internalTriggerRef;

  useLightDismiss(open, (node) => Boolean(rootRef.current?.contains(node)), () => onOpenChange(false));

  useEffect(() => {
    if (!open) return;

    const onKeyDown = (event: KeyboardEvent) => {
      // Consume Escape before a containing settings sheet's document-level focus trap.
      // A mouse-opened popover in WebKit may leave focus on the document body.
      if (event.key === "Escape" && !event.isComposing && !event.defaultPrevented) {
        event.preventDefault();
        event.stopPropagation();
        onOpenChange(false);
        requestAnimationFrame(() => activeTriggerRef.current?.focus());
      }
    };

    document.addEventListener("keydown", onKeyDown, true);
    return () => document.removeEventListener("keydown", onKeyDown, true);
  }, [activeTriggerRef, open, onOpenChange]);

  return (
    <div className="desktop-popover" ref={rootRef}>
      <button
        ref={activeTriggerRef}
        type="button"
        className={triggerClassName}
        aria-label={ariaLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        disabled={disabled}
        onKeyDown={onTriggerKeyDown}
        onClick={() => onOpenChange(!open)}
      >
        {trigger}
      </button>
      {open && (
        <div className={`desktop-popover-content place-${placement} ${contentClassName}`} role="presentation">
          {children}
        </div>
      )}
    </div>
  );
}

import { useRef, type KeyboardEvent, type PointerEvent, type ReactNode } from "react";
import { useGlide } from "./useGlide";

/** What a menu's keys move through. */
export const MENU_ITEM = '[role="menuitem"]:not(:disabled), [role="menuitemradio"]:not(:disabled), [role="menuitemcheckbox"]:not(:disabled)';

/**
 * The items of a menu. The arrow keys, Home and End move between them, the pointer takes the keyboard
 * along, and one highlight glides to the item both are on. With a `label` it is the menu itself; without
 * one, what holds it is.
 */
export function MenuList({ label, className = "", children }: { label?: string; className?: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const fill = useRef<HTMLSpanElement>(null);
  const { over, point } = useGlide(box, fill);

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const items = [...event.currentTarget.querySelectorAll<HTMLElement>(MENU_ITEM)];
    if (items.length === 0) return;
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = event.key === "ArrowDown" ? (at + 1) % items.length
      : event.key === "ArrowUp" ? (at <= 0 ? items.length : at) - 1
        : event.key === "Home" ? 0
          : event.key === "End" ? items.length - 1
            : -1;
    if (next < 0) return;
    event.preventDefault();
    items[next].focus();
    point(items[next]);
  };
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    if (event.pointerType === "touch") return;
    const item = (event.target as Element).closest<HTMLElement>(MENU_ITEM);
    if (!item || !box.current?.contains(item)) return;
    if (item !== document.activeElement) item.focus({ preventScroll: true });
    if (item !== over.current) point(item);
  };
  // Off the menu nothing is about to be chosen; the keyboard stays with the menu and starts at an end.
  const onPointerLeave = (event: PointerEvent<HTMLDivElement>) => {
    if (event.pointerType === "touch" || !over.current) return;
    if (box.current?.contains(document.activeElement)) box.current.focus({ preventScroll: true });
    point(null);
  };

  return (
    <div
      ref={box}
      {...(label ? { role: "menu", "aria-label": label } : {})}
      tabIndex={-1}
      className={`glide-list menu ${className}`.trim()}
      onKeyDown={onKeyDown}
      onPointerMove={onPointerMove}
      onPointerLeave={onPointerLeave}
    >
      <span ref={fill} className="glide-fill" aria-hidden="true" />
      {children}
    </div>
  );
}

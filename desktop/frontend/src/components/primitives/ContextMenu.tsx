import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { Icon } from "./Icon";
import type { IconName } from "./icons";

export type ContextMenuItem =
  // `checked` makes the item one choice of several (menuitemradio); with `toggle` it is an on/off item of its own (menuitemcheckbox).
  // `detail` is a quiet second line under the label (a thread's status and time).
  | { kind?: "item"; id: string; label: string; detail?: string; icon?: IconName; keys?: string; danger?: boolean; disabled?: boolean; checked?: boolean; toggle?: boolean; run: () => void }
  | { kind: "separator" };

type Props = {
  open: boolean;
  at: { x: number; y: number };
  label: string;
  items: ContextMenuItem[];
  onClose: () => void;
};

const ENABLED_ITEM = '[role="menuitem"]:not(:disabled), [role="menuitemradio"]:not(:disabled), [role="menuitemcheckbox"]:not(:disabled)';

/**
 * A menu at a point in the viewport (a right-click, or a key on an element). It closes at once when
 * dismissed, and focus goes back to whatever had it when the menu opened.
 */
export function ContextMenu({ open, at, label, items, onClose }: Props) {
  const menuRef = useRef<HTMLDivElement>(null);
  const [placed, setPlaced] = useState<{ left: number; top: number } | null>(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;

  // At the point, flipped left or up when it would overflow the window, then kept inside it.
  useLayoutEffect(() => {
    const menu = menuRef.current;
    if (!open || !menu) {
      setPlaced(null);
      return;
    }
    const { offsetWidth: width, offsetHeight: height } = menu;
    const left = at.x + width > window.innerWidth ? at.x - width : at.x;
    const top = at.y + height > window.innerHeight ? at.y - height : at.y;
    const next = {
      left: Math.max(0, Math.min(left, window.innerWidth - width)),
      top: Math.max(0, Math.min(top, window.innerHeight - height)),
    };
    // Same position: keep the state, so a parent that re-renders with new item arrays costs no extra render.
    setPlaced((current) => (current && current.left === next.left && current.top === next.top ? current : next));
  }, [open, at.x, at.y, items]);

  useEffect(() => {
    if (!open) return;
    const returnTo = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    menuRef.current?.querySelector<HTMLElement>(ENABLED_ITEM)?.focus();
    return () => {
      if (returnTo?.isConnected) returnTo.focus();
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!menuRef.current?.contains(event.target as Node)) closeRef.current();
    };
    // Escape and Tab close from wherever focus is, not only from inside the menu.
    const onKeyDown = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "Escape" && event.key !== "Tab") return;
      event.preventDefault();
      event.stopPropagation();
      closeRef.current();
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, [open]);

  if (!open) return null;

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const nodes = Array.from(menuRef.current?.querySelectorAll<HTMLElement>(ENABLED_ITEM) ?? []);
    if (nodes.length === 0) return;
    const index = nodes.indexOf(document.activeElement as HTMLElement);
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        nodes[(index + 1) % nodes.length].focus();
        break;
      case "ArrowUp":
        event.preventDefault();
        nodes[index <= 0 ? nodes.length - 1 : index - 1].focus();
        break;
      case "Home":
        event.preventDefault();
        nodes[0].focus();
        break;
      case "End":
        event.preventDefault();
        nodes[nodes.length - 1].focus();
        break;
      case "Enter":
      case " ":
        // The item's own click runs it and closes the menu; preventing the key keeps the native click from doubling it.
        event.preventDefault();
        if (index >= 0) nodes[index].click();
        break;
    }
  }

  return createPortal(
    <div
      ref={menuRef}
      role="menu"
      aria-label={label}
      className="popover menu is-fixed-menu"
      style={{ left: placed?.left ?? at.x, top: placed?.top ?? at.y }}
      onKeyDown={onKeyDown}
      onKeyUp={(event) => {
        if (event.key === " ") event.preventDefault();
      }}
    >
      {items.map((item, index) => item.kind === "separator" ? (
        <div key={`sep-${index}`} role="separator" className="menu-sep" />
      ) : (
        <button
          key={item.id}
          type="button"
          role={item.checked === undefined ? "menuitem" : item.toggle ? "menuitemcheckbox" : "menuitemradio"}
          aria-checked={item.checked}
          disabled={item.disabled}
          className={`menu-item ${item.danger ? "is-danger" : ""}`}
          onClick={() => {
            item.run();
            closeRef.current();
          }}
        >
          {item.icon && <Icon name={item.icon} size={14} />}
          <span className="menu-item-body"><span>{item.label}</span>{item.detail && <span className="menu-item-sub">{item.detail}</span>}</span>
          {item.keys && <kbd className="kbd">{item.keys}</kbd>}
        </button>
      ))}
    </div>,
    document.body
  );
}

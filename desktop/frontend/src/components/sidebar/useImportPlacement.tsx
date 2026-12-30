import { useLayoutEffect, useRef, useState, type DragEvent } from "react";
import type { Locale } from "../../lib/i18n/app-copy";
import { ContextMenu } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { menuBelow, menuTriggers } from "../sessions/useSessionMenu";
import { sidebarCopy } from "./sidebar-copy";

const KEY = "lcx-sidebar-import-placement";
const DRAG = "application/x-lcx-import-entry";
type Position = { slot: number; footer: boolean };

function saved(last: number): Position {
  try {
    const value = JSON.parse(localStorage.getItem(KEY) ?? "null");
    if (Number.isInteger(value?.slot) && value.slot >= 0) {
      return { slot: Math.min(value.slot, last), footer: value.footer === true };
    }
  } catch { /* Window preferences may be unavailable. */ }
  return { slot: last, footer: false };
}

// Slots are gaps between the other buttons, not row indices including the dragged entry. The
// layout never moves under a drag; only the insertion line does. Pinning remembers the old gap.
export function useImportPlacement(last: number, locale: Locale, label: string, enabled: boolean, onOpen: () => void) {
  const copy = sidebarCopy[locale];
  const [position, setPosition] = useState(() => saved(last));
  const [target, setTarget] = useState<number | "footer" | null>(null);
  const [at, setAt] = useState<{ x: number; y: number } | null>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const restore = useRef(false);
  const { slot, footer } = position;
  function move(next: Position) {
    restore.current = true;
    setPosition(next);
    try {
      localStorage.setItem(KEY, JSON.stringify(next));
    } catch { /* Keep the choice for this window. */ }
  }
  useLayoutEffect(() => {
    if (!enabled) {
      setAt(null);
      setTarget(null);
    }
    if (restore.current) trigger.current?.focus();
    restore.current = false;
  }, [enabled, position]);

  const destination = (event: DragEvent<HTMLDivElement>, pin: boolean) => {
    if (!enabled || !event.dataTransfer.types.includes(DRAG)) return null;
    if (pin) return "footer";
    const row = (event.target as Element).closest<HTMLElement>("[data-nav-index]");
    if (!row) return slot;
    const box = row.getBoundingClientRect();
    return Number(row.dataset.navIndex) + Number(event.clientY > box.top + box.height / 2);
  };
  function dropZone(pin: boolean) {
    return {
      onDragOver(event: DragEvent<HTMLDivElement>) {
        const to = destination(event, pin);
        if (to === null) return;
        event.preventDefault();
        event.dataTransfer.dropEffect = "move";
        setTarget(to);
      },
      onDragLeave(event: DragEvent<HTMLDivElement>) {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setTarget(null);
      },
      onDrop(event: DragEvent<HTMLDivElement>) {
        const to = destination(event, pin);
        if (to === null) return;
        event.preventDefault();
        setTarget(null);
        move(to === "footer" ? { slot, footer: true } : { slot: to, footer: false });
      },
    };
  }
  const entry = (
    <div className={`side-wrap side-import ${at ? "is-held" : ""}`} key="import">
      <button
        ref={trigger}
        type="button"
        className="side-row is-entry"
        data-page="import"
        title={`${label}\n${copy.importPosition}`}
        aria-keyshortcuts="Shift+F10"
        aria-haspopup="dialog"
        disabled={!enabled}
        draggable={enabled}
        onDragStart={(event) => {
          event.dataTransfer.setData(DRAG, "import");
          event.dataTransfer.effectAllowed = "move";
        }}
        onDragEnd={() => setTarget(null)}
        {...menuTriggers(setAt)}
        onClick={onOpen}
      >
        <span className="side-lead"><Icon name="import" size={16} /></span>
        <span className="side-title">{label}</span>
      </button>
      <span className="side-actions">
        <button
          type="button" className="side-action" disabled={!enabled}
          aria-label={copy.importPosition} title={copy.importPosition} aria-haspopup="menu" aria-expanded={!!at}
          onClick={(event) => {
            event.currentTarget.focus();
            setAt(menuBelow(event.currentTarget, 4));
          }}
        >
          <Icon name="more" size={14} />
        </button>
      </span>
    </div>
  );
  const menu = (
    <ContextMenu
      open={enabled && at !== null} at={at ?? { x: 0, y: 0 }} label={label} onClose={() => setAt(null)}
      items={[
        { id: "up", label: copy.moveUp, icon: "moveUp", disabled: footer || !slot, run: () => move({ slot: slot - 1, footer }) },
        { id: "down", label: copy.moveDown, icon: "moveDown", disabled: footer || slot === last, run: () => move({ slot: slot + 1, footer }) },
        { id: "footer", label: footer ? copy.returnToNav : copy.pinToFooter, icon: "pin", run: () => move({ slot, footer: !footer }) },
      ]}
    />
  );
  return {
    slot, footer, entry, menu,
    nav: dropZone(false),
    foot: { ...dropZone(true), "data-pin": target === "footer" || undefined },
    marker: (index: number) => target === index ? "before" : target === last && index === last - 1 ? "after" : undefined,
  };
}

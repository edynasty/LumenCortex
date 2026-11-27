/*
 * "All tabs" (docs/desktop-2.0/module-1-shell/DESIGN.md §8.5): a filter field over the strip's tabs.
 * ↑/↓ move, Enter picks (never during IME composition), Escape closes and gives the focus back to the
 * button that opened it; a press outside, or the focus leaving it (`F6`, a shortcut), closes it.
 */
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { Icon } from "../../components/primitives/Icon";
import { useLightDismiss } from "../../components/primitives/useLightDismiss";
import { useListCursor } from "../../components/primitives/useListCursor";
import { normalizeQuery } from "../../lib/search-text";
import type { TabView } from "./TabStrip";

export type AllTabsLabels = { allTabs: string; allTabsFilter: string; allTabsEmpty: string; pinned: string };

type Props = {
  /** The bottom-right corner of the button: the list hangs from it, inside the window. */
  at: { x: number; y: number };
  tabs: TabView[];
  activeId: string;
  labels: AllTabsLabels;
  onPick: (id: string) => void;
  onClose: () => void;
  /**
   * Where Escape puts the focus: the button that opened the list. Not the element focused when the list
   * opened: WebKit on macOS does not focus a button on a mouse click, so that is not the button.
   */
  returnFocus: () => void;
};

const MARGIN = 8;

export function AllTabsPopover({ at, tabs, activeId, labels, onPick, onClose, returnFocus }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [left, setLeft] = useState<number | null>(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const returnRef = useRef(returnFocus);
  returnRef.current = returnFocus;

  const shown = useMemo(() => {
    const q = normalizeQuery(query);
    return q ? tabs.filter((tab) => normalizeQuery(tab.title).includes(q)) : tabs;
  }, [query, tabs]);
  // The rows' identity, not the array: the strip's owner builds a new tab list on every render (it renders
  // as a run reports progress), and that must not send the keyboard's row back to the top (S4-IR-F01).
  const { cursor, step, pointerMove } = useListCursor(shown.length, shown.map((tab) => tab.id).join("\n"));

  useLayoutEffect(() => {
    const width = ref.current?.offsetWidth ?? 0;
    setLeft(Math.max(MARGIN, Math.min(at.x - width, window.innerWidth - width - MARGIN)));
  }, [at.x]);

  // The popover stays invisible until it is placed, and an invisible field cannot take the focus
  // (autoFocus would silently miss): the field is focused once the popover shows.
  const placed = left !== null;
  useLayoutEffect(() => {
    if (placed) field.current?.focus();
  }, [placed]);

  useEffect(() => {
    list.current?.querySelector(".is-cursor")?.scrollIntoView?.({ block: "nearest" });
  }, [cursor]);

  useLightDismiss(true, (node) => Boolean(ref.current?.contains(node)), () => closeRef.current());

  const dismiss = () => {
    closeRef.current();
    // The button that opened the list is outside it: hand the focus back after the close has unmounted
    // the list and its light-dismiss listener, or the focus move reads as a second dismissal (S4V-F02).
    requestAnimationFrame(() => returnRef.current());
  };
  const pick = (tab: TabView | undefined) => {
    if (!tab) return;
    closeRef.current();
    onPick(tab.id);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      step(event.key === "ArrowDown" ? 1 : -1);
    } else if (event.key === "Enter") {
      event.preventDefault();
      pick(shown[cursor]);
    } else if (event.key === "Escape" || event.key === "Tab") {
      event.preventDefault();
      event.stopPropagation();
      dismiss();
    }
  };

  return createPortal(
    <div
      ref={ref}
      role="dialog"
      aria-label={labels.allTabs}
      className="popover is-fixed-menu all-tabs"
      style={{ left: left ?? at.x, top: at.y + 4, visibility: left === null ? "hidden" : undefined }}
    >
      <label className="search-field all-tabs-filter">
        <Icon name="search" size={13} />
        <input
          ref={field}
          value={query}
          spellCheck={false}
          placeholder={labels.allTabsFilter}
          aria-label={labels.allTabsFilter}
          role="combobox"
          aria-expanded={shown.length > 0}
          aria-controls={shown.length > 0 ? "all-tabs-list" : undefined}
          aria-activedescendant={shown[cursor] ? `all-tabs-${shown[cursor].id}` : undefined}
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={onKeyDown}
        />
      </label>
      {shown.length === 0 && <p className="popover-empty" role="status">{labels.allTabsEmpty}</p>}
      <div ref={list} className="all-tabs-list" role="listbox" id="all-tabs-list" aria-label={labels.allTabs} hidden={shown.length === 0}>
        {shown.map((tab, index) => (
          <button
            key={tab.id}
            id={`all-tabs-${tab.id}`}
            type="button"
            role="option"
            tabIndex={-1}
            aria-selected={index === cursor}
            aria-current={tab.id === activeId ? "page" : undefined}
            className={`menu-item${index === cursor ? " is-cursor" : ""}`}
            onMouseMove={pointerMove(index)}
            onClick={() => pick(tab)}
          >
            {tab.running && tab.runningMark ? tab.runningMark : <Icon name={tab.icon} size={14} />}
            <span className="menu-item-body"><span>{tab.title}</span></span>
            {tab.pinned && <><Icon name="pin" size={12} className="all-tabs-pin" /><span className="sr-only">{labels.pinned}</span></>}
            {tab.id === activeId && <Icon name="checkmark" size={14} className="all-tabs-active" />}
          </button>
        ))}
      </div>
    </div>,
    document.body,
  );
}

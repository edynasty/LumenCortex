/*
 * Reordering tabs by dragging them along the strip (docs/desktop-2.0/DESIGN_SYSTEM.md §6). Pointer
 * events with capture: no drag-and-drop library and no HTML5 drag, whose drag image and drop rules
 * WKWebView handles differently. A press on a movable tab that travels more than START px becomes a
 * drag (a shorter one stays a click). The tab itself follows the pointer along the strip, so its own
 * slot stays empty; a 2px line marks where it will land; releasing on the strip moves it there.
 * Escape, a release well above or below the strip, losing the pointer or the window put it back.
 *
 * Per-move updates write two transforms directly; React renders only when a drag starts and ends, so
 * a drag costs no re-render per pointer event.
 */
import { useCallback, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type RefObject } from "react";

/** Where a tab may land, as an index among the other tabs (the store's move()); null: it does not move. */
export type MoveRange = (id: string) => readonly [number, number] | null;

/** Travel, in px, before a press becomes a drag. */
const START = 4;
/** How far above or below the strip, in px, a release still lands. */
const BAND = 24;
/** The ends of a scrolled list, in px, that scroll it while a tab is dragged over them. */
const EDGE = 24;
/** The fastest that scrolling goes, in px per frame. */
const MAX_STEP = 16;
/** Half the gap between two tabs (--sp-1): where the landing line sits beside the last or first tab. */
const HALF_GAP = 2;

type Drag = {
  id: string;
  el: HTMLElement;
  pointerId: number;
  /** The press. */
  x0: number;
  y0: number;
  /** The pointer now. */
  x: number;
  y: number;
  /** The pointer's distance from the tab's left edge at the press. */
  grab: number;
  /** The tab's left edge and the list's scroll offset at the press: with the scroll now they give the tab's own slot. */
  left: number;
  scroll: number;
  width: number;
  range: readonly [number, number];
  /** The tab's index among the others: landing here changes nothing. */
  from: number;
  /** Where a release would put it; null while the pointer is off the strip. */
  target: number | null;
  active: boolean;
  frame: number;
};

export function useTabReorder(
  listRef: RefObject<HTMLDivElement | null>,
  range: MoveRange,
  onMove: ((id: string, toIndex: number) => void) | undefined,
) {
  const drag = useRef<Drag | null>(null);
  const dropRef = useRef<HTMLDivElement>(null);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  // The latest props for the stable handlers below.
  const latest = useRef({ range, onMove });
  latest.current = { range, onMove };

  const place = useCallback(() => {
    const d = drag.current;
    const list = listRef.current;
    if (!d || !list) return;
    const box = list.getBoundingClientRect();
    const slot = d.left - (list.scrollLeft - d.scroll);
    // Where the pointer would put the tab. The tab itself stays inside the list, but the place it lands
    // follows the pointer: the list is as wide as its tabs, so clamping the landing place too would
    // reach the last tab's own centre and never pass it, and the last place would be un-droppable.
    const wanted = d.x - d.grab;
    const left = Math.max(box.left, Math.min(wanted, box.right - d.width));
    d.el.style.transform = `translateX(${left - slot}px)`;

    const centre = wanted + d.width / 2;
    const rects = Array.from(list.querySelectorAll<HTMLElement>('[role="tab"]'))
      .filter((el) => el !== d.el)
      .map((el) => el.getBoundingClientRect());
    const passed = rects.filter((rect) => rect.left + rect.width / 2 < centre).length;
    const onStrip = d.y >= box.top - BAND && d.y <= box.bottom + BAND;
    d.target = onStrip ? Math.max(d.range[0], Math.min(passed, d.range[1])) : null;

    const drop = dropRef.current;
    if (!drop) return;
    const show = d.target !== null && d.target !== d.from;
    drop.hidden = !show;
    if (!show || d.target === null) return;
    const before = rects[d.target - 1];
    const after = rects[d.target];
    const x = before && after ? (before.right + after.left) / 2 : before ? before.right + HALF_GAP : after.left - HALF_GAP;
    drop.style.transform = `translateX(${x - box.left + list.scrollLeft}px)`;
  }, [listRef]);

  const finish = useRef<(commit: boolean) => void>(() => undefined);

  const onKey = useCallback((event: KeyboardEvent) => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    event.stopPropagation();
    finish.current(false);
  }, []);
  const onBlur = useCallback(() => finish.current(false), []);

  // While a tab is dragged over either end of a list that scrolls, the list scrolls toward it.
  const scroll = useCallback(() => {
    const d = drag.current;
    const list = listRef.current;
    if (!d || !list) return;
    if (list.scrollWidth > list.clientWidth) {
      const box = list.getBoundingClientRect();
      const step = d.x < box.left + EDGE ? -Math.min(MAX_STEP, Math.ceil((box.left + EDGE - d.x) / 2))
        : d.x > box.right - EDGE ? Math.min(MAX_STEP, Math.ceil((d.x - box.right + EDGE) / 2))
        : 0;
      const before = list.scrollLeft;
      if (step !== 0) list.scrollLeft = before + step;
      if (list.scrollLeft !== before) place();
    }
    d.frame = requestAnimationFrame(scroll);
  }, [listRef, place]);

  finish.current = (commit) => {
    const d = drag.current;
    if (!d) return;
    drag.current = null;
    cancelAnimationFrame(d.frame);
    window.removeEventListener("keydown", onKey, true);
    window.removeEventListener("blur", onBlur);
    d.el.style.transform = "";
    if (dropRef.current) dropRef.current.hidden = true;
    if (d.el.hasPointerCapture(d.pointerId)) d.el.releasePointerCapture(d.pointerId);
    if (!d.active) return;
    setDraggingId(null);
    if (commit && d.target !== null && d.target !== d.from) latest.current.onMove?.(d.id, d.target);
  };

  useEffect(() => () => finish.current(false), []);

  /**
   * A press on tab `id`: the start of a possible drag. Only the primary pointer's main button, and not
   * ⌃-click (a context menu); a scripted "pointerdown" that is not a real PointerEvent is no press here.
   */
  const press = useCallback((event: ReactPointerEvent<HTMLElement>, id: string) => {
    const list = listRef.current;
    const allowed = latest.current.range(id);
    if (!event.isPrimary || event.button !== 0 || event.ctrlKey || drag.current || !list || !allowed || !latest.current.onMove) return;
    const el = event.currentTarget;
    const rect = el.getBoundingClientRect();
    try {
      el.setPointerCapture(event.pointerId);
    } catch {
      return;
    }
    drag.current = {
      id, el, pointerId: event.pointerId,
      x0: event.clientX, y0: event.clientY, x: event.clientX, y: event.clientY,
      grab: event.clientX - rect.left, left: rect.left, scroll: list.scrollLeft, width: rect.width,
      range: allowed, from: Array.from(list.querySelectorAll('[role="tab"]')).indexOf(el),
      target: null, active: false, frame: 0,
    };
  }, [listRef]);

  const move = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    const d = drag.current;
    if (!d || event.pointerId !== d.pointerId) return;
    d.x = event.clientX;
    d.y = event.clientY;
    if (!d.active) {
      if (Math.hypot(d.x - d.x0, d.y - d.y0) <= START) return;
      d.active = true;
      setDraggingId(d.id);
      window.addEventListener("keydown", onKey, true);
      window.addEventListener("blur", onBlur);
      d.frame = requestAnimationFrame(scroll);
    }
    place();
  }, [onKey, onBlur, place, scroll]);

  const release = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    if (drag.current?.pointerId === event.pointerId) finish.current(event.type === "pointerup");
  }, []);

  return {
    draggingId,
    dropRef,
    press,
    handlers: { onPointerMove: move, onPointerUp: release, onPointerCancel: release, onLostPointerCapture: release },
  };
}

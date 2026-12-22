import { useEffect, useLayoutEffect, useRef, type RefObject } from "react";

/*
 * The close-time width lock (docs/desktop-2.0/module-1-shell/DESIGN.md §8.6). A tab closed with the
 * pointer leaves at once, but nothing else moves under the pointer: the list keeps its width, so the
 * "+" stays put; tabs left of the closed one keep theirs; tabs right of it take its width, so the next
 * tab's × lands where the last one was. Tabs size to their titles, so keeping each tab's own width
 * would not do that. A scrolled (overflowing) strip also keeps its scroll extent: a spacer at its end
 * takes up what the close removed, so the browser does not clamp the scroll position and shift every
 * tab. The lock lifts when the pointer leaves the strip, the window resizes, a drag starts or a tab
 * is added; the widths then ease back to their titles.
 *
 * The inline widths set here are the only inline styles on these elements (TabStrip renders no
 * `style`), so React leaves them in place across renders.
 */

type Lock = { list: number; extent: number; widths: Map<string, number> };
type Unlock = { elements: HTMLElement[]; timer: number };

const tabId = (element: HTMLElement) => element.id.slice("tab-".length);
const LOCKED = "is-width-locked";
const PAD = "--tab-lock-pad";

function setWidth(element: HTMLElement, px: number | null) {
  element.style.width = px === null ? "" : `${px}px`;
  element.style.flex = px === null ? "" : "none";
}

/** An element's edge in the list's scroll coordinates (the list has no border or padding). */
function scrollEdge(list: HTMLElement, element: HTMLElement, edge: "left" | "right"): number {
  return element.getBoundingClientRect()[edge] - list.getBoundingClientRect().left + list.scrollLeft;
}

function dropExtent(list: HTMLElement) {
  list.classList.remove(LOCKED);
  list.style.removeProperty(PAD);
}

function reducedMotion(): boolean {
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
}

export function useCloseWidthLock(listRef: RefObject<HTMLElement | null>, tabCount: number) {
  const lock = useRef<Lock | null>(null);
  const unlock = useRef<Unlock | null>(null);
  const count = useRef(tabCount);

  const tabElements = () => Array.from(listRef.current?.querySelectorAll<HTMLElement>('[role="tab"]') ?? []);

  const apply = () => {
    const list = listRef.current;
    const current = lock.current;
    if (!list || !current) return;
    setWidth(list, current.list);
    for (const element of tabElements()) {
      const width = current.widths.get(tabId(element));
      if (width !== undefined) setWidth(element, width);
    }
    list.classList.add(LOCKED);
  };

  // An unlock in flight ends where it was going, at once.
  const settle = () => {
    const running = unlock.current;
    if (!running) return;
    unlock.current = null;
    window.clearTimeout(running.timer);
    for (const element of running.elements) setWidth(element, null);
    listRef.current?.classList.remove("is-unlocking");
  };

  /** Call before closing `id` with the pointer. */
  const lockFor = (id: string) => {
    const list = listRef.current;
    if (!list) return;
    settle();
    const tabs = tabElements();
    const at = tabs.findIndex((element) => tabId(element) === id);
    if (at < 0) return;
    // All reads before any write. Tabs left of the closed one keep the width they have now: in a strip
    // narrower than its titles they are shrunk, and the space a close frees would widen them.
    const sizes = tabs.map((element) => element.getBoundingClientRect().width);
    const widths = new Map(lock.current?.widths);
    widths.delete(id);
    tabs.forEach((element, index) => {
      if (index > at) widths.set(tabId(element), sizes[at]);
      else if (index < at && !widths.has(tabId(element))) widths.set(tabId(element), sizes[index]);
    });
    // A second close in a row keeps the first one's list width and extent: they are still what stands.
    const extent = lock.current?.extent ?? list.scrollWidth;
    lock.current = { list: lock.current?.list ?? list.getBoundingClientRect().width, extent, widths };
    // The end spacer (tabs.css `.is-width-locked::after`) is sized now, while the closed tab is still
    // there: any layout after React removes it would already have clamped the scroll position. It is
    // oversized while the widths change, so the layout this measurement forces cannot clamp either.
    list.style.setProperty(PAD, `${extent}px`);
    apply();
    const shift = at + 1 < tabs.length ? scrollEdge(list, tabs[at + 1], "left") - scrollEdge(list, tabs[at], "left") : 0;
    const end = at + 1 < tabs.length
      ? scrollEdge(list, tabs[tabs.length - 1], "right") - shift
      : at > 0 ? scrollEdge(list, tabs[at - 1], "right") : 0;
    list.style.setProperty(PAD, `${Math.max(0, extent - end)}px`);
  };

  /** Lifts the lock; the widths ease back unless `animate` is false or motion is reduced. */
  const release = (animate = true) => {
    const current = lock.current;
    const list = listRef.current;
    if (!current) return;
    lock.current = null;
    if (!list) return;
    dropExtent(list);
    const elements = [list, ...tabElements().filter((element) => current.widths.has(tabId(element)))];
    if (!animate || reducedMotion()) {
      for (const element of elements) setWidth(element, null);
      return;
    }
    // One read of the locked widths and one of the natural ones, then the transition runs on its own.
    const from = elements.map((element) => element.getBoundingClientRect().width);
    for (const element of elements) setWidth(element, null);
    const to = elements.map((element) => element.getBoundingClientRect().width);
    if (from.every((width, index) => Math.abs(width - to[index]) < 0.5)) return;
    elements.forEach((element, index) => setWidth(element, from[index]));
    void list.offsetWidth;
    list.classList.add("is-unlocking");
    elements.forEach((element, index) => setWidth(element, to[index]));
    const seconds = Number.parseFloat(getComputedStyle(list).transitionDuration) || 0;
    unlock.current = { elements, timer: window.setTimeout(settle, seconds * 1000 + 50) };
  };

  // Keep the locked widths on the tabs that are still there after each render.
  useLayoutEffect(apply);

  // A new tab lifts the lock: it would otherwise take a width that belongs to no tab.
  useLayoutEffect(() => {
    if (tabCount > count.current) release(false);
    count.current = tabCount;
  }, [tabCount]);

  useEffect(() => {
    const onResize = () => release(false);
    window.addEventListener("resize", onResize);
    return () => {
      window.removeEventListener("resize", onResize);
      window.clearTimeout(unlock.current?.timer);
    };
  }, []);

  return { lockFor, release };
}

import { useCallback, useEffect, useLayoutEffect, useState, type RefObject } from "react";
import { revealOffset } from "./reveal";

/**
 * The tab list's scroll state: whether it overflows (the all-tabs button shows), which ends hide tabs
 * (those ends fade, tabs.css), and the active tab kept whole and clear of a fade (revealOffset) as it
 * changes or the list changes size. `measure` is also the list's scroll handler.
 */
export function useTabListScroll(listRef: RefObject<HTMLDivElement | null>, tabs: unknown, activeId: string) {
  const [overflowing, setOverflowing] = useState(false);
  const [clip, setClip] = useState({ start: false, end: false });

  const revealActive = useCallback(() => {
    const list = listRef.current;
    const active = list?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!list || !active) return;
    const box = list.getBoundingClientRect();
    const tab = active.getBoundingClientRect();
    const fade = parseFloat(getComputedStyle(list).getPropertyValue("--tab-fade")) || 0;
    const next = revealOffset(list, { left: tab.left - box.left + list.scrollLeft, width: tab.width }, fade);
    if (Math.abs(next - list.scrollLeft) >= 0.5) list.scrollLeft = next;
  }, [listRef]);
  const measure = useCallback(() => {
    const list = listRef.current;
    if (!list) return;
    const over = list.scrollWidth > list.clientWidth;
    setOverflowing(over);
    const start = over && list.scrollLeft > 1;
    const end = over && list.scrollLeft + list.clientWidth < list.scrollWidth - 1;
    setClip((prev) => (prev.start === start && prev.end === end ? prev : { start, end }));
  }, [listRef]);

  useLayoutEffect(measure, [tabs, measure]);
  useLayoutEffect(() => {
    const list = listRef.current;
    if (!list || typeof ResizeObserver === "undefined") return;
    // A resize can push the active tab out of view, so it is brought back in as the list changes size.
    const observer = new ResizeObserver(() => {
      measure();
      revealActive();
    });
    observer.observe(list);
    return () => observer.disconnect();
  }, [listRef, measure, revealActive]);
  useEffect(revealActive, [activeId, revealActive]);

  return { overflowing, clip, measure };
}

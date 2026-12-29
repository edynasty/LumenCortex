import { useCallback, useEffect, useRef, type RefObject } from "react";

/** The sticky file header: what lies under it is not the first thing the reader sees. */
const HEAD = 32;

type Kept = { element: HTMLElement; code: string; path: string; top: number };

/** A row's code without its line numbers, which move when lines are added above it. */
const codeOf = (element: Element) => [...element.querySelectorAll("code")].map((code) => code.textContent).join("\n");

/** The first of `items`, in order down the page, that ends below `line`. */
function firstBelow(items: ArrayLike<Element>, line: number): HTMLElement | undefined {
  let low = 0;
  let high = items.length;
  while (low < high) {
    const middle = (low + high) >> 1;
    if (items[middle].getBoundingClientRect().bottom > line) high = middle;
    else low = middle + 1;
  }
  return items[low] as HTMLElement | undefined;
}

/**
 * Keeps the line the reader is on where it is while what is above it changes its height: a file is drawn
 * and turns out taller than the room held for it, a comment opens, the agent rewrites a file. WebKit has
 * no scroll anchoring of its own. `onCurrent` is told which file is at the top of the view.
 */
export function useKeptPlace(scroller: RefObject<HTMLElement>, content: RefObject<HTMLElement>, onCurrent: (path: string) => void) {
  const kept = useRef<Kept>();
  const tell = useRef(onCurrent);
  tell.current = onCurrent;

  /** Notes the row at the top of the view as the one to keep. */
  const note = useCallback(() => {
    const view = scroller.current;
    if (!view || !content.current) return;
    const top = view.getBoundingClientRect().top;
    const section = firstBelow(content.current.children, top + HEAD);
    if (!section) return;
    const path = section.dataset.path ?? "";
    const piece = firstBelow(section.querySelectorAll("[data-piece]"), top + HEAD);
    const row = piece && firstBelow(piece.children, top + HEAD);
    const element = row ?? piece ?? section;
    kept.current = { element, code: row ? codeOf(row) : "", path, top: element.getBoundingClientRect().top - top };
    tell.current(path);
  }, [content, scroller]);

  const settle = useCallback(() => {
    const view = scroller.current;
    const place = kept.current;
    if (!view || !place || view.scrollTop === 0) return note();
    let { element } = place;
    if (!element.isConnected || (place.code && codeOf(element) !== place.code)) {
      // The row was drawn anew: the same code in the same file, nearest to where they stood.
      const section = [...(content.current?.children ?? [])].find((item): item is HTMLElement => (item as HTMLElement).dataset.path === place.path);
      const top = view.getBoundingClientRect().top + place.top;
      const distance = (item: Element) => Math.abs(item.getBoundingClientRect().top - top);
      const same = place.code.trim() ? [...(section?.querySelectorAll<HTMLElement>("[data-row]") ?? [])].filter((item) => codeOf(item) === place.code) : [];
      element = same.reduce<HTMLElement | undefined>((best, item) => (!best || distance(item) < distance(best) ? item : best), undefined) ?? element;
      if (!element.isConnected) return note();
    }
    const moved = element.getBoundingClientRect().top - view.getBoundingClientRect().top - place.top;
    if (Math.abs(moved) >= 1) view.scrollTop += moved;
    note();
  }, [content, note, scroller]);

  useEffect(() => {
    const view = scroller.current;
    const inside = content.current;
    if (!view || !inside) return;
    view.addEventListener("scroll", note, { passive: true });
    // Told after layout and before paint, so the correction is never seen.
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(settle);
    observer?.observe(inside);
    note();
    return () => {
      view.removeEventListener("scroll", note);
      observer?.disconnect();
    };
  }, [content, note, scroller, settle]);

  return { note };
}

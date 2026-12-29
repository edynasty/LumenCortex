import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { PIECE, ROW_HEIGHT, type DiffMode } from "./rows";
import { useKeptPlace } from "./useKeptPlace";

/** One column of the code font at --mono-size, and what a row spends on its numbers and its sign. */
const COLUMN = 7.25;
const GUTTER = 62;
/** Below this the two columns of the split layout are too narrow to read. */
const SPLIT_FROM = 680;
/** From here a unified row shows both sides' numbers. */
const BOTH_NUMBERS_FROM = 720;

/** The diff scroller: its width and what fits in it, the file being read, and going to a row. */
export function useDiffView({ root, scroller, content, wrap, mode }: {
  root: RefObject<HTMLElement>;
  scroller: RefObject<HTMLDivElement>;
  content: RefObject<HTMLDivElement>;
  wrap: boolean;
  mode: DiffMode;
}) {
  const [width, setWidth] = useState({ root: 0, code: 0 });
  const [current, setCurrent] = useState("");
  /** The file someone went to: at the end of the list it cannot reach the top of the view. */
  const goal = useRef("");
  const walk = useRef(0);

  const { note } = useKeptPlace(scroller, content, (path) => { if (!goal.current) setCurrent(path); });

  useLayoutEffect(() => {
    const measure = () => {
      const next = { root: root.current?.clientWidth ?? 0, code: scroller.current?.clientWidth ?? 0 };
      setWidth((held) => (held.root === next.root && held.code === next.code ? held : next));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    if (root.current) observer.observe(root.current);
    if (scroller.current) observer.observe(scroller.current);
    return () => observer.disconnect();
  }, [root, scroller]);

  useEffect(() => {
    const view = scroller.current;
    const free = () => { goal.current = ""; walk.current++; };
    view?.addEventListener("wheel", free, { passive: true });
    view?.addEventListener("pointerdown", free);
    return () => {
      view?.removeEventListener("wheel", free);
      view?.removeEventListener("pointerdown", free);
      free();
    };
  }, [scroller]);

  const sectionOf = useCallback((path: string) => (
    [...(content.current?.children ?? [])].find((item): item is HTMLElement => (item as HTMLElement).dataset.path === path)
  ), [content]);

  /** Brings a file to the top of the view, or one of its rows into it. */
  const goTo = useCallback((path: string, row?: number) => {
    goal.current = path;
    setCurrent(path);
    const turn = ++walk.current;
    // A row far away is not drawn yet: go near it, let it be drawn, then stand on it.
    const step = (left: number) => {
      const view = scroller.current;
      const section = sectionOf(path);
      if (turn !== walk.current || !view || !section) return;
      const top = view.getBoundingClientRect().top;
      const target = row === undefined ? undefined : section.querySelector<HTMLElement>(`[data-row="${row}"]`);
      if (target) {
        const box = target.getBoundingClientRect();
        if (box.top < top + 40 || box.bottom > top + view.clientHeight - 40) view.scrollTop += box.top - top - view.clientHeight / 3;
        note();
        return;
      }
      const piece = row === undefined ? undefined : section.querySelectorAll("[data-piece]")[Math.floor(row / PIECE)];
      view.scrollTop += piece ? piece.getBoundingClientRect().top - top + (row! % PIECE) * ROW_HEIGHT - view.clientHeight / 3 : section.getBoundingClientRect().top - top;
      note();
      if (row !== undefined && left > 0) requestAnimationFrame(() => step(left - 1));
    };
    step(12);
  }, [note, scroller, sectionOf]);

  /** After a file whose header was stuck to the top has folded, its header stays where it was. */
  const holdHead = useCallback((path: string) => {
    const view = scroller.current;
    const section = sectionOf(path);
    if (!view || !section) return;
    const above = section.getBoundingClientRect().top - view.getBoundingClientRect().top;
    if (above < 0) view.scrollTop += above;
    note();
  }, [note, scroller, sectionOf]);

  const isStuck = useCallback((path: string) => {
    const section = sectionOf(path);
    return Boolean(section && scroller.current && section.getBoundingClientRect().top < scroller.current.getBoundingClientRect().top);
  }, [scroller, sectionOf]);

  // Nothing is laid out before the first measure (and never in a test): everything has room.
  const code = width.code || 1_000;
  const splitFits = code >= SPLIT_FROM;
  const shownMode: DiffMode = splitFits ? mode : "unified";
  const bothNumbers = code >= BOTH_NUMBERS_FROM;
  const room = shownMode === "split" ? code / 2 - GUTTER : code - GUTTER - (bothNumbers ? 40 : 0);
  return {
    width: width.root || 1_000,
    current,
    goTo,
    holdHead,
    isStuck,
    splitFits,
    mode: shownMode,
    bothNumbers,
    // In steps, so dragging the panel's edge does not work the heights out anew for every pixel.
    wrapAt: wrap ? Math.max(12, Math.floor(room / COLUMN / 4) * 4) : undefined,
  };
}

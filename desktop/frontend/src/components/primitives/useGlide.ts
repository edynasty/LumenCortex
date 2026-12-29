import { useLayoutEffect, useRef, type RefObject } from "react";
import { placeMark } from "./useMark";

/**
 * One highlight, `fill`, for whatever of `box` is pointed at: it glides from one place to the next and
 * fades where it had none. What `current` finds has a mark of its own and gets no highlight.
 */
export function useGlide(box: RefObject<HTMLElement>, fill: RefObject<HTMLElement>, current?: string) {
  const over = useRef<Element | null>(null);

  function point(target: Element | null) {
    if (!box.current || !fill.current) return;
    const travel = over.current !== null;
    over.current = target;
    if (target && !(current && target.matches(current))) placeMark(box.current, fill.current, target, travel);
    else fill.current.style.opacity = "0";
  }

  // The list changed under a pointer that stands still: the highlight stays with its row, or goes with it.
  useLayoutEffect(() => {
    if (!over.current || !box.current || !fill.current) return;
    if (!over.current.isConnected || (current && over.current.matches(current))) point(null);
    else placeMark(box.current, fill.current, over.current, false);
  });

  return { over, point };
}

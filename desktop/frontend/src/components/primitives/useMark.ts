import { useEffect, useLayoutEffect, useRef, type RefObject } from "react";

/**
 * Puts `mark`, an absolutely positioned child of `box`, over `target`. It travels there with the
 * transition its class names, or lands at once.
 */
export function placeMark(box: HTMLElement, mark: HTMLElement, target: Element | null, travel: boolean) {
  const to = target?.getBoundingClientRect();
  if (!to || to.width === 0 || to.height === 0) {
    mark.style.opacity = "0";
    return false;
  }
  const from = box.getBoundingClientRect();
  if (!travel) mark.dataset.snap = "";
  mark.style.transform = `translate(${to.left - from.left - box.clientLeft + box.scrollLeft}px, ${to.top - from.top - box.clientTop + box.scrollTop}px)`;
  mark.style.width = `${to.width}px`;
  mark.style.height = `${to.height}px`;
  mark.style.opacity = "1";
  if (!travel) {
    void mark.offsetWidth; // the jump is laid out before its transition comes back
    delete mark.dataset.snap;
  }
  return true;
}

/**
 * Keeps `mark` over the child of `box` that `selector` finds: it travels when another child is the one,
 * and follows without a motion of its own when the same child moved or changed its size. A child is told
 * apart by its `data-mark-key`, so a list that renders its rows anew keeps its mark still.
 */
export function useMark(box: RefObject<HTMLElement>, mark: RefObject<HTMLElement>, selector: string) {
  const shown = useRef<unknown>(null);
  const settle = useRef(() => {});
  settle.current = () => {
    if (!box.current || !mark.current) return;
    const target = box.current.querySelector<HTMLElement>(selector);
    const key = target && (target.dataset.markKey ?? target);
    const travel = shown.current !== null && key !== shown.current;
    shown.current = placeMark(box.current, mark.current, target, travel) ? key : null;
  };
  useLayoutEffect(() => settle.current());
  useEffect(() => {
    if (!box.current || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => settle.current());
    observer.observe(box.current);
    return () => observer.disconnect();
  }, [box]);
}

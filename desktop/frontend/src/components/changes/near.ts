/*
 * Drawing only what is near the viewport: each scroller marked `data-diff-scroller` watches the parts in
 * it, and a part away from the view holds its room with an empty box of the same height.
 */
import { useLayoutEffect, useRef, useState, type RefObject } from "react";

/** How far outside the view a part is already drawn: more than one screen, so a flick meets drawn code. */
const MARGIN = 1_200;

type Watch = { observe: (element: Element, tell: (near: boolean) => void) => () => void };
const watches = new WeakMap<Element, Watch>();

function watchOf(root: Element): Watch {
  const made = watches.get(root);
  if (made) return made;
  const tellers = new WeakMap<Element, (near: boolean) => void>();
  const observer = new IntersectionObserver((entries) => {
    for (const entry of entries) tellers.get(entry.target)?.(entry.isIntersecting);
  }, { root, rootMargin: `${MARGIN}px 0px` });
  const watch: Watch = {
    observe: (element, tell) => {
      tellers.set(element, tell);
      observer.observe(element);
      return () => observer.unobserve(element);
    },
  };
  watches.set(root, watch);
  return watch;
}

function isNear(root: Element, element: Element): boolean {
  const view = root.getBoundingClientRect();
  const box = element.getBoundingClientRect();
  return box.bottom >= view.top - MARGIN && box.top <= view.bottom + MARGIN;
}

/**
 * Whether the element is near its scroller's view; known before the first paint. `onLeave` is called while
 * what was drawn still stands, for its height.
 */
export function useNear(ref: RefObject<HTMLElement>, onLeave?: (element: HTMLElement) => void): boolean {
  const [near, setNear] = useState(false);
  const leave = useRef(onLeave);
  leave.current = onLeave;
  useLayoutEffect(() => {
    const element = ref.current;
    const root = element?.closest("[data-diff-scroller]");
    if (!element || !root || typeof IntersectionObserver === "undefined") {
      setNear(true);
      return;
    }
    setNear(isNear(root, element));
    return watchOf(root).observe(element, (now) => {
      if (!now) leave.current?.(element);
      setNear(now);
    });
  }, [ref]);
  return near;
}

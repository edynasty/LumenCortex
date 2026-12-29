/*
 * The view of a thread stays at its end while the reader is there: it glides after the text that is being
 * written. The reader's own movement always wins. Moving up, or opening something, lets go at once; being
 * back at the end takes hold again.
 */
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";

/** This close to the end counts as being there. */
const AT_END = 24;
/** Of the way that is left, the part covered in 16 ms. */
const GLIDE = 0.22;
/** What the reader opens or closes has its new height by then (Fold). */
const FOLD_MS = 400;
const KEYS_UP = new Set(["ArrowUp", "PageUp", "Home"]);

type Options = {
  scroller: RefObject<HTMLElement>;
  content: RefObject<HTMLElement>;
  /** The thread has something to show; the view starts at its end. */
  ready: boolean;
  /** The first row loaded: rows put before it must not move what is being read. */
  firstSeq: number | undefined;
  /** Older history is on screen, whose end is not the thread's. */
  historical: boolean;
};

export function useThreadFollow({ scroller, content, ready, firstSeq, historical }: Options) {
  /** Off the end, and whether the thread has grown since. */
  const [away, setAway] = useState<false | { fresh: boolean }>(false);
  const following = useRef(true);
  const frame = useRef(0);
  const at = useRef(0);
  /** Until then the thread changes its height because of the reader, not because something was written. */
  const own = useRef(0);

  const left = useCallback(() => {
    const view = scroller.current;
    return view ? view.scrollHeight - view.clientHeight - view.scrollTop : 0;
  }, [scroller]);
  const place = useCallback((top: number) => {
    const view = scroller.current;
    if (!view) return;
    view.scrollTop = top;
    at.current = view.scrollTop;
  }, [scroller]);
  const letGo = useCallback(() => {
    following.current = false;
    cancelAnimationFrame(frame.current);
    frame.current = 0;
  }, []);

  const glide = useCallback(() => {
    if (frame.current || !following.current) return;
    const still = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    let time = 0;
    const step = (now: number) => {
      frame.current = 0;
      const view = scroller.current;
      if (!view || !following.current) return;
      const rest = left();
      if (rest <= 0.5) return;
      const passed = time ? Math.min(64, now - time) : 16;
      time = now;
      // Far behind (a long row, a tab that was hidden) there is nothing to follow with the eye.
      const move = still || rest > view.clientHeight ? rest : Math.max(1, rest * (1 - (1 - GLIDE) ** (passed / 16)));
      place(view.scrollTop + move);
      frame.current = requestAnimationFrame(step);
    };
    frame.current = requestAnimationFrame(step);
  }, [left, place, scroller]);

  // Before the first paint of the thread the view is at its end.
  useLayoutEffect(() => {
    if (!ready) return;
    following.current = true;
    place(scroller.current?.scrollHeight ?? 0);
  }, [ready, place, scroller]);

  // Rows added above push the text down; the view goes with it. (WebKit has no scroll anchoring.)
  const shown = useRef({ firstSeq, height: 0 });
  useLayoutEffect(() => {
    const view = scroller.current;
    if (!view) return;
    const { firstSeq: before, height } = shown.current;
    if (firstSeq !== undefined && before !== undefined && firstSeq < before) {
      own.current = performance.now() + FOLD_MS;
      place(view.scrollTop + view.scrollHeight - height);
    }
    shown.current = { firstSeq, height: view.scrollHeight };
  });

  useEffect(() => {
    if (historical) letGo();
  }, [historical, letGo]);

  useEffect(() => {
    const view = scroller.current;
    const inner = content.current;
    if (!view || !inner) return;
    let height = inner.offsetHeight;
    const resized = new ResizeObserver(() => {
      const grew = inner.offsetHeight > height + 1;
      height = inner.offsetHeight;
      shown.current.height = view.scrollHeight;
      if (following.current) glide();
      else if (left() <= AT_END) setAway(false);
      else {
        const fresh = grew && performance.now() > own.current;
        setAway((current) => (current && (current.fresh || !fresh) ? current : { fresh }));
      }
    });
    resized.observe(inner);
    resized.observe(view);

    const scrolled = () => {
      const top = view.scrollTop;
      const up = top < at.current - 1;
      at.current = top;
      // A shorter thread moves the view up as well, and that is still the end.
      if (left() <= AT_END) {
        if (!historical) following.current = true;
        setAway(false);
        return;
      }
      if (up) letGo();
      if (!following.current) setAway((current) => current || { fresh: false });
    };
    const wheel = (event: WheelEvent) => { if (event.deltaY < 0) letGo(); };
    const key = (event: KeyboardEvent) => { if (KEYS_UP.has(event.key) || (event.key === " " && event.shiftKey)) letGo(); };
    let touch = 0;
    const touchStart = (event: TouchEvent) => { touch = event.touches[0]?.clientY ?? 0; };
    const touchMove = (event: TouchEvent) => { if ((event.touches[0]?.clientY ?? 0) > touch) letGo(); };
    // What the reader opens or closes grows under the pointer; the view stays with it.
    let settle = 0;
    const opened = (event: MouseEvent) => {
      if (!(event.target instanceof Element) || !event.target.closest("[aria-expanded], summary")) return;
      const held = following.current;
      letGo();
      own.current = performance.now() + FOLD_MS;
      window.clearTimeout(settle);
      if (held) settle = window.setTimeout(() => { if (!historical && left() <= AT_END) following.current = true; }, FOLD_MS);
    };
    view.addEventListener("scroll", scrolled, { passive: true });
    view.addEventListener("wheel", wheel, { passive: true });
    view.addEventListener("keydown", key);
    view.addEventListener("touchstart", touchStart, { passive: true });
    view.addEventListener("touchmove", touchMove, { passive: true });
    view.addEventListener("click", opened, true);
    return () => {
      resized.disconnect();
      window.clearTimeout(settle);
      cancelAnimationFrame(frame.current);
      frame.current = 0;
      view.removeEventListener("scroll", scrolled);
      view.removeEventListener("wheel", wheel);
      view.removeEventListener("keydown", key);
      view.removeEventListener("touchstart", touchStart);
      view.removeEventListener("touchmove", touchMove);
      view.removeEventListener("click", opened, true);
    };
  }, [scroller, content, historical, glide, left, letGo]);

  /** Back to the end, and to following it. */
  const jump = useCallback(() => {
    following.current = true;
    setAway(false);
    const view = scroller.current;
    // From far away the view starts one screen short of the end, so the way there is always a short one.
    if (view && left() > view.clientHeight) place(view.scrollHeight - view.clientHeight * 2);
    glide();
  }, [glide, left, place, scroller]);

  return { away, jump };
}

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { advance, arrive, cutAt, startPace } from "../../lib/live-reply-pace";

/** Between two steps. The words fade in, so more steps than this would not be seen. */
const STEP_MS = 32;

/**
 * As much of a growing text as should be read now (lib/live-reply-pace.ts). `from` was there before and
 * is shown at once; `done` shows the rest at once, and so does a text that never grew here.
 */
export function useLiveReplyText(text: string, done: boolean, from = 0): string {
  const [cut, setCut] = useState(() => (done ? text.length : cutAt(text, from)));
  const pace = useRef(startPace(cut, 0));
  const target = useRef(text);
  const frame = useRef(0);

  useLayoutEffect(() => {
    const previous = target.current;
    target.current = text;
    if (done) return;
    // Another answer took this one's place.
    if (!text.startsWith(previous.slice(0, pace.current.at))) pace.current = startPace(0, performance.now());
    if (from > pace.current.at) pace.current = startPace(from, performance.now());
    pace.current = arrive(pace.current, text.length, performance.now());
    const step = () => {
      const now = performance.now();
      if (now - pace.current.time >= STEP_MS) {
        pace.current = advance(pace.current, now);
        setCut(cutAt(target.current, pace.current.at));
      }
      frame.current = pace.current.due.length ? requestAnimationFrame(step) : 0;
    };
    if (!frame.current) frame.current = requestAnimationFrame(step);
  }, [text, done, from]);

  useEffect(() => () => {
    cancelAnimationFrame(frame.current);
    frame.current = 0;
  }, [done]);

  return done || cut >= text.length ? text : text.slice(0, Math.max(cut, cutAt(text, from)));
}

import { useRef, type ReactNode } from "react";

/**
 * Keeps the last ready content on screen, out of reach, while the next one is being read, so a reload or
 * a change of scope never blanks the pane. With nothing to keep yet it shows `waiting`, which the
 * stylesheet brings in late: a quick read shows no text about reading at all.
 */
export function Held({ ready, waiting, children }: { ready: boolean; waiting: ReactNode; children: ReactNode }) {
  const last = useRef<ReactNode>(null);
  if (ready) last.current = children;
  if (last.current === null) return <p className="setting-waiting" role="status">{waiting}</p>;
  return <div className="setting-held" aria-busy={!ready} {...(ready ? {} : { inert: "" })}>{last.current}</div>;
}

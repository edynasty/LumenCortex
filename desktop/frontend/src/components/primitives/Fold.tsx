import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { usePresence } from "./usePresence";

/**
 * A part that opens and closes in place: its height travels and what is below moves along. It holds its
 * children only while it is open or closing. Open on its first render, it stands there without moving.
 */
export function Fold({ open, id, className = "", children }: { open: boolean; id?: string; className?: string; children: ReactNode }) {
  const { present } = usePresence(open, "--dur-base");
  const [expanded, setExpanded] = useState(open);
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    // The browser has to have laid the closed fold out before it opens, or there is nothing to move from.
    if (open) void ref.current?.offsetHeight;
    setExpanded(open);
  }, [open]);
  if (!present) return null;
  return (
    <div ref={ref} id={id} className={`fold ${className}`.trim()} data-state={expanded ? "open" : "closed"}>
      <div className="fold-body">{children}</div>
    </div>
  );
}

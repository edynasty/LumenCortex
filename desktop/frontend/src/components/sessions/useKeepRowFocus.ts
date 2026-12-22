import { useEffect, useRef, type FocusEvent, type RefObject } from "react";

/**
 * Keeps the keyboard focus in a list whose rows can leave under it (module-2-agents DESIGN §5: a gate
 * approved in place, a session handled elsewhere, an action button that goes once there is nothing
 * left to approve). When the focused element is removed the focus falls to the page; after any
 * render that left it there, it goes to the row now at the same position, or the last one, or
 * `fallback` (a selector inside the container) when no row is left.
 *
 * Returns the focus handlers for the container. A focus that moved elsewhere on purpose (Tab out, a
 * click outside) is left alone.
 */
export function useKeepRowFocus(container: RefObject<HTMLElement | null>, rowSelector: string, fallback?: string) {
  const inside = useRef(false);
  const lastRow = useRef(0);

  useEffect(() => {
    const element = container.current;
    if (!element || !inside.current) return;
    if (document.activeElement && document.activeElement !== document.body) return;
    const rows = [...element.querySelectorAll<HTMLElement>(rowSelector)];
    const target = rows[Math.min(lastRow.current, rows.length - 1)] ?? (fallback ? element.querySelector<HTMLElement>(fallback) : null);
    if (target) target.focus();
    else inside.current = false;
  });

  return {
    onFocus: (event: FocusEvent<HTMLElement>) => {
      inside.current = true;
      const items = [...event.currentTarget.querySelectorAll(rowSelector)].map((row) => row.closest("li") ?? row);
      const at = items.findIndex((item) => item.contains(event.target));
      if (at >= 0) lastRow.current = at;
    },
    onBlur: (event: FocusEvent<HTMLElement>) => {
      // A null relatedTarget is a removed element or the window losing focus: neither is a choice to leave.
      if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget as Node)) inside.current = false;
    },
  };
}

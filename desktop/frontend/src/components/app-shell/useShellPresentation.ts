import { useLayoutEffect, useRef, useState, type RefObject } from "react";

/** Maximizing is temporary. Never persist it as the user's chosen split width. */
export function usePanelExpansion(scope: string, visible: boolean, bottom: boolean) {
  const [expanded, setExpanded] = useState(false);
  useLayoutEffect(() => setExpanded(false), [scope, visible, bottom]);
  return { expanded: visible && expanded, toggle: () => setExpanded(!expanded), restore: () => setExpanded(false) };
}

/** Animate the existing content box, not a keyed subtree: editors, drafts and terminals must survive. */
export function usePageMotion(root: RefObject<HTMLDivElement>, page: string) {
  const last = useRef(page);
  useLayoutEffect(() => {
    if (last.current === page) return;
    last.current = page;
    const content = root.current?.querySelector<HTMLElement>(".main-content");
    if (!content) return;
    content.dataset.arrival = content.dataset.arrival === "a" ? "b" : "a";
  }, [root, page]);
}

/** The click also covers keyboard activation. A quick tap still gets a complete press and release. */
export function pressFeedback(event: { target: EventTarget | null }) {
  if (!(event.target instanceof Element)) return;
  const button = event.target.closest<HTMLButtonElement>("button:enabled:not([aria-disabled=true])");
  if (!button?.animate || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const style = getComputedStyle(button);
  const duration = parseFloat(style.getPropertyValue("--dur-base"));
  if (!duration) return;
  const depth = button.offsetWidth > 96 ? 0.99 : 0.952;
  button.animate([{ scale: "1" }, { scale: String(depth), offset: 0.3 }, { scale: "1" }], {
    duration, easing: style.getPropertyValue("--ease-standard").trim(),
  });
}

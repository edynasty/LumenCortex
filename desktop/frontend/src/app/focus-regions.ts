/*
 * F6 / ⇧F6 (module-1-shell DESIGN §8.3): the keyboard moves between the window's regions, the elements
 * marked `data-region` (title row, rail, sidebar, main pane, bottom panel, right-hand column), in DOM
 * order, which is also the Tab order. Only regions on screen count. Entering a region focuses what last
 * had focus in it, else its first tabbable element, else the region itself.
 */

const TABBABLE = [
  "a[href]", "button:not([disabled])", "input:not([disabled])", "select:not([disabled])", "textarea:not([disabled])",
  '[tabindex]:not([tabindex="-1"])', '[contenteditable="true"]',
].join(", ");

const lastFocused = new WeakMap<Element, HTMLElement>();

function shown(element: Element): boolean {
  if (element.closest('[hidden], [inert], [aria-hidden="true"]')) return false;
  const rect = element.getBoundingClientRect();
  return rect.width > 0 && rect.height > 0;
}

/** The regions on screen, in DOM order. */
export function visibleRegions(doc: Document = document): HTMLElement[] {
  return Array.from(doc.querySelectorAll<HTMLElement>("[data-region]")).filter(shown);
}

function entryPoint(region: HTMLElement): HTMLElement {
  const last = lastFocused.get(region);
  if (last && last.isConnected && region.contains(last) && shown(last) && !last.matches(":disabled")) return last;
  // A resize handle is a way to change the region, not a place to work in it.
  const first = Array.from(region.querySelectorAll<HTMLElement>(TABBABLE))
    .find((element) => element.tabIndex >= 0 && element.getAttribute("role") !== "separator" && shown(element));
  if (first) return first;
  if (!region.hasAttribute("tabindex")) region.tabIndex = -1;
  return region;
}

/** Moves focus one region forward or back; false when no region is on screen. */
export function focusRegion(step: 1 | -1, doc: Document = document): boolean {
  const regions = visibleRegions(doc);
  if (regions.length === 0) return false;
  const active = doc.activeElement;
  const current = regions.findIndex((region) => active instanceof Node && region.contains(active));
  // Outside every region, both directions go to the main pane.
  const target = current < 0
    ? regions.find((region) => region.dataset.region === "main") ?? regions[0]
    : regions[(current + step + regions.length) % regions.length];
  entryPoint(target).focus();
  return true;
}

/** Remembers, per region, the element that last had focus in it. Returns the cleanup. */
export function trackRegionFocus(doc: Document = document): () => void {
  const onFocusIn = (event: FocusEvent) => {
    const target = event.target;
    if (!(target instanceof HTMLElement)) return;
    const region = target.closest("[data-region]");
    if (region && region !== target) lastFocused.set(region, target);
  };
  doc.addEventListener("focusin", onFocusIn);
  return () => doc.removeEventListener("focusin", onFocusIn);
}

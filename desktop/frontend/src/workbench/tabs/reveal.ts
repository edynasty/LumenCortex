/**
 * Where the tab list scrolls to show the active tab: whole, and clear of the fade at an edge that
 * still has tabs beyond it (tabs.css `--tab-fade`), so its icon and close glyph are never washed out.
 * A tab already clear stays put. At either end of the list the offset stops at 0 or the end, where
 * that side has no fade. A list too narrow for the tab and both fades centres the tab, so each side
 * gets the same share of the room. `tab.left` is measured from the start of the list's content.
 */
export function revealOffset(
  list: { scrollLeft: number; clientWidth: number; scrollWidth: number },
  tab: { left: number; width: number },
  fade: number,
): number {
  const max = Math.max(0, list.scrollWidth - list.clientWidth);
  const clamp = (offset: number) => Math.min(max, Math.max(0, offset));
  const room = list.clientWidth - tab.width;
  if (room < 2 * fade) return clamp(tab.left - room / 2);
  if (tab.left - fade < list.scrollLeft) return clamp(tab.left - fade);
  const right = tab.left + tab.width + fade;
  if (right > list.scrollLeft + list.clientWidth) return clamp(right - list.clientWidth);
  return list.scrollLeft;
}

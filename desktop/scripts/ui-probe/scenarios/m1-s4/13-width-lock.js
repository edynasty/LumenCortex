// @screenshot width-lock-820
// The real Escape closed the list and gave the focus back to its button. Then the close-time width lock
// (DESIGN §8.6) in WebKit's own layout, at 820 with the strip scrolled to its end, the case where a
// shorter strip would clamp the scroll position: the × of the second-to-last tab is pressed where it
// stands (the element under that point, as a pointer would), and the next tab's × must come to rest under
// the same point with the scroll position and the + unmoved. Then a real click on that point, after one in
// the drag zone that activates the window (see 07); that one takes the pointer off the strip.
const [escape] = __NATIVE__;
await probe.wait(() => !probe.exists(".all-tabs"), { timeout: 3000, label: "All Tabs closed" });
await probe.settle();
const button = probe.q('.lc-window > .toolbar button[aria-haspopup="dialog"]');
const focusBack = document.activeElement === button;
const list = probe.q(".lc-window > .toolbar .tabstrip-list");
list.scrollLeft = list.scrollWidth;
await probe.settle();
const strip = () => ({
  tabs: probe.qa('.lc-window > .toolbar [role="tab"]').length,
  scrollLeft: Math.round(list.scrollLeft), overflow: list.scrollWidth - list.clientWidth,
  plus: Math.round(probe.q(".lc-window > .toolbar .tabstrip-new, .lc-window > .toolbar .tabstrip > .icon-btn")?.getBoundingClientRect().left ?? -1),
  locked: list.classList.contains("is-width-locked"),
});
const tabs = probe.qa('.lc-window > .toolbar [role="tab"]');
const target = tabs[tabs.length - 2];
const glyph = target.querySelector(".tab-close").getBoundingClientRect();
const x = Math.round(glyph.left + glyph.width / 2);
const y = Math.round(glyph.top + glyph.height / 2);
const underPoint = () => document.elementFromPoint(x, y)?.closest(".tab-close")?.closest('[role="tab"]')?.textContent.trim() ?? null;
const before = { ...strip(), under: underPoint() };
probe.click(document.elementFromPoint(x, y).closest(".tab-close"));
await probe.wait(() => strip().tabs === before.tabs - 1, { timeout: 3000, label: "tab closed" });
await probe.settle();
const after = { ...strip(), under: underPoint() };
window.__s4.lock = { x, y, after };
return {
  escape, focusBack, point: { x, y }, before, after,
  native: [{ action: "click", x: probe.titleRow().drag.x, y: probe.titleRow().drag.y }, { action: "click", x, y }],
  pass: focusBack && before.overflow > 0 && before.scrollLeft > 0 && after.locked && after.scrollLeft === before.scrollLeft
    && after.plus === before.plus && after.under !== null && after.under !== before.under,
};

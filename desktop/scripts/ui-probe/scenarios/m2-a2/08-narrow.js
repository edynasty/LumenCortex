// @screenshot home-560
// In the 560 minimum window (sidebar a drawer) the column is about 536 wide: every row keeps its title,
// status and time on one 36px line, the detail truncates first, and nothing scrolls sideways.
probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
await probe.wait(() => probe.exists("#home-needs-you"), { timeout: 5000, label: "home again" });
await probe.resize(560, 760);
await probe.settle();
const column = Math.round(probe.q(".home-sections").getBoundingClientRect().width);
const rows = probe.qa(".home-rows .brief-row");
const times = rows.map((el) => getComputedStyle(el.querySelector(".brief-row-time")).display !== "none");
const fits = rows.map((el) => {
  const box = el.getBoundingClientRect();
  return [".brief-row-title", ".brief-row-time"].every((sel) => { const r = el.querySelector(sel).getBoundingClientRect(); return r.left >= box.left - 1 && r.right <= box.right + 1; });
});
const heights = rows.map((el) => Math.round(el.getBoundingClientRect().height));
const overflow = document.documentElement.scrollWidth - innerWidth;
return {
  column, times, fits, heights, overflow,
  pass: column >= 420 && times.every(Boolean) && fits.every(Boolean) && heights.every((h) => h === 36) && overflow === 0,
};

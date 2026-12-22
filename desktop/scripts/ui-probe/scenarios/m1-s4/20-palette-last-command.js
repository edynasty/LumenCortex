// @screenshot palette-last-command
// The real ↓ presses took the cursor to the last command, scrolled into view in the list. Then a real
// Escape, a real click in the drag zone and a real click on All Tabs, for F6 out of it (S4-IR-O03).
const presses = __NATIVE__;
await probe.settle();
const field = probe.q(".palette .palette-input input");
const last = window.__s4.commands - 1;
const row = document.getElementById(`palette-${last}`);
const list = probe.q(".palette .palette-list").getBoundingClientRect();
const box = row?.getBoundingClientRect();
const inView = Boolean(box) && box.top >= list.top - 1 && box.bottom <= list.bottom + 1;
const button = probe.q('.lc-window > .toolbar button[aria-haspopup="dialog"]').getBoundingClientRect();
// Measured at step 18: the open palette covers the title row here, and a zone measured now is empty (it
// was, until 2026-11-27: the click went to the window's left edge at x 0, which activated it most times).
const zone = window.__s4.zone;
return {
  presses: presses.length, active: field.getAttribute("aria-activedescendant"), lastRow: row?.querySelector(".palette-label")?.textContent.trim(), inView,
  native: [
    { action: "key", key: "escape" },
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(button.left + button.width / 2), y: Math.round(button.top + button.height / 2) },
  ],
  pass: field.getAttribute("aria-activedescendant") === `palette-${last}` && inView,
};

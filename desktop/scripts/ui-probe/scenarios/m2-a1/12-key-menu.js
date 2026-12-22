// The real ⇧F10 on Alpha's row opened the same menu under the row, with the focus on its first item; a
// real Escape closes it and the focus is back on the row. ⇧F10 is no native menu's key equivalent (the
// app menu does not claim it), so AppKit hands it to the page.
const [key] = __NATIVE__;
await probe.wait(() => probe.exists('[role="menu"]'), { timeout: 3000, label: "the menu by ⇧F10" });
await probe.settle();
const row = probe.qa(".sessions-row").find((el) => el.getAttribute("title") === "Alpha turn ends");
const items = probe.qa('[role="menu"] [role="menuitem"]');
const menu = probe.q('[role="menu"]').getBoundingClientRect();
const under = row.getBoundingClientRect();
const labels = items.map((el) => el.textContent.trim());
const focused = document.activeElement === items[0];
const marked = probe.q(".sessions-row-wrap.is-menu-open .sessions-row")?.getAttribute("title");
// The menu's top edge at the row's bottom edge, its left edge at the row's (DESIGN §3.4).
const placed = Math.round(menu.top) === Math.round(under.bottom) && Math.round(menu.left) === Math.round(under.left);
return {
  key, labels, focused, marked, placed,
  native: [{ action: "key", key: "escape" }],
  pass: labels.length === 4 && focused && marked === "Alpha turn ends" && placed,
};

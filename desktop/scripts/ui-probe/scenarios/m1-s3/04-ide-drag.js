// The active window moved with the mouse with the IDE in front (native window bounds before and after),
// and the presses changed nothing in the page. Then a real click on README.md in the explorer. The runner
// hands activation back after each native batch, and a first click on an inactive window only activates
// it (WKWebView does not accept the first mouse, as Electron's default does not: the first run on
// 2026-11-25 lost the click this way), so a click in the drag zone comes first, as a person's would.
const [click, drag] = __NATIVE__;
await probe.settle();
const checked = probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode;
const row = probe.titleRow();
const item = probe.qa('.ide-tree [role="treeitem"]').find((el) => el.getAttribute("title") === "README.md");
const box = item.getBoundingClientRect();
return {
  click, moved: drag.moved, activeBefore: drag.activeBefore, checked, editors: probe.qa('.ide-tabs-list [role="tab"]').length,
  native: [{ action: "click", x: row.drag.x, y: row.drag.y }, { action: "click", x: box.left + box.width / 2, y: box.top + box.height / 2 }],
  pass: drag.activeBefore && Math.abs(drag.moved.dx + 140) <= 2 && Math.abs(drag.moved.dy - 20) <= 2 && checked === "ide",
};

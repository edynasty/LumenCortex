// The tab dragged past its neighbour's centre landed after it and is the active tab; the window did not
// move, and nothing of the drag is left on screen (no lifted tab, no landing line). Then a real ⌘T,
// delivered to the app's process and handled by the native menu's key equivalent.
const [, drag] = __NATIVE__;
await probe.settle();
const { id, after, order } = window.__r3.reorder;
const now = probe.tabs().map((tab) => tab.id);
const expected = order.filter((tabId) => tabId !== id);
expected.splice(expected.indexOf(after) + 1, 0, id);
const residue = probe.exists(".tab.is-dragging") || !probe.q(".tab-drop").hidden
  || probe.qa('[role="tab"]').some((el) => el.style.transform !== "");
return {
  moved: drag.moved, order: now, expected, residue,
  native: [{ action: "key", key: "t", modifiers: ["cmd"] }],
  pass: drag.activeBefore && Math.abs(drag.moved.dx) <= 1 && Math.abs(drag.moved.dy) <= 1
    && JSON.stringify(now) === JSON.stringify(expected) && probe.tabs().find((tab) => tab.selected)?.id === id && !residue,
};

// Pressing a tab and dragging it down off the strip left the window where it was and the order as it
// was (a release well below the strip puts the tab back), and the press activated the tab. Then real
// input reorders: a click makes the app active, then the third tab is dragged right past the centre of
// the fourth.
const [, drag] = __NATIVE__;
await probe.settle();
const selected = probe.tabs().find((tab) => tab.selected);
const order = probe.tabs().map((tab) => tab.id);
const row = probe.titleRow();
const [moving, next] = probe.qa('[role="tab"]').slice(2, 4);
const a = moving.getBoundingClientRect();
const b = next.getBoundingClientRect();
const dx = Math.round(b.left + b.width / 2 - (a.left + a.width / 2) + 12);
window.__r3.reorder = { id: moving.id, after: next.id, order };
return {
  moved: drag.moved, activeBefore: drag.activeBefore, pressed: window.__r3.pressed, selected, events: window.__r3.events.splice(0),
  native: [
    { action: "click", x: row.drag.x, y: row.drag.y },
    { action: "drag", x: a.left + a.width / 2, y: a.top + a.height / 2, dx, dy: 0 },
  ],
  pass: drag.activeBefore && Math.abs(drag.moved.dx) <= 1 && Math.abs(drag.moved.dy) <= 1 && selected?.id === window.__r3.pressed
    && JSON.stringify(order) === JSON.stringify(window.__r3.tabs.map((tab) => tab.id)),
};

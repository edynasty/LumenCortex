// The active window moved with the mouse (native window bounds before and after the gesture), and the
// presses changed nothing in the page. Then real input on a tab: a click makes the app active, then
// press an inactive tab and drag it; a tab is not a window drag region.
const [click, drag] = __NATIVE__;
await probe.settle();
const events = window.__r3.events.splice(0);
const tabsSame = JSON.stringify(probe.tabs()) === JSON.stringify(window.__r3.tabs);
const row = probe.titleRow();
const target = probe.qa('[role="tab"]')[1];
const box = target.getBoundingClientRect();
window.__r3.pressed = target.id;
return {
  click, moved: drag.moved, activeBefore: drag.activeBefore, events, tabsSame,
  native: [
    { action: "click", x: row.drag.x, y: row.drag.y },
    { action: "drag", x: box.left + box.width / 2, y: box.top + box.height / 2, dx: -120, dy: 70 },
  ],
  pass: drag.activeBefore && Math.abs(drag.moved.dx + 160) <= 2 && Math.abs(drag.moved.dy - 20) <= 2 && tabsSame,
};

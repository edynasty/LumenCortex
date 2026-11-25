// What a first press-and-drag on the inactive window did is recorded, not asserted (MANUAL_UAT in
// module-1-shell/ACCEPTANCE.md). Then the case a person meets while working in the window: a click makes
// the app active, then press in the drag zone and move.
const [drag] = __NATIVE__;
await probe.settle();
const row = probe.titleRow();
const inactive = { moved: drag.moved, activeBefore: drag.activeBefore, activeAfter: drag.activeAfter, events: window.__r3.events.splice(0) };
return {
  inactive,
  native: [{ action: "click", x: row.drag.x, y: row.drag.y }, { action: "drag", x: row.drag.x, y: row.drag.y, dx: -160, dy: 20 }],
  pass: JSON.stringify(probe.tabs()) === JSON.stringify(window.__r3.tabs),
};

// Real drag from the 560 title row's drag zone, after a click has made the app active.
const [{ window: win }] = __NATIVE__;
const row = probe.titleRow();
return {
  win,
  native: [{ action: "click", x: row.drag.x, y: row.drag.y }, { action: "drag", x: row.drag.x, y: row.drag.y, dx: -120, dy: 60 }],
  pass: win.width === innerWidth && win.height === innerHeight,
};

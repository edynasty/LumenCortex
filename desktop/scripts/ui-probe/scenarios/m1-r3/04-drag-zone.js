// CARBON-F01, real input: press in the title row's drag zone (six tabs open) and move the mouse. First
// with the app inactive, as the probe runs it: a measurement of what a first press on a background
// window does. Mouse points are client coordinates: the web view fills the window (full-size content),
// checked here against the native window bounds the previous step read.
const [{ window: win }] = __NATIVE__;
const row = probe.titleRow();
window.__r3 = { tabs: probe.tabs(), events: [] };
for (const type of ["pointerdown", "mousedown", "mouseup"]) {
  window.addEventListener(type, (event) => window.__r3.events.push({
    type, detail: event.detail, buttons: event.buttons, x: event.clientX, y: event.clientY,
    drag: getComputedStyle(event.target).getPropertyValue("--wails-draggable").trim(), at: Math.round(performance.now()),
  }), true);
}
return {
  win, inner: [innerWidth, innerHeight], drag: row.drag,
  // Vertical part small: see m1-s3/03-ide-front.js (macOS holds a dragged window's edge at the Dock).
  native: [{ action: "drag", x: row.drag.x, y: row.drag.y, dx: -160, dy: 20 }],
  pass: win.width === innerWidth && win.height === innerHeight && row.drag.length >= 96,
};

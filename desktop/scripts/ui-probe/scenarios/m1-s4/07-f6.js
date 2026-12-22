// The real F6 presses went through the regions on screen in DOM order and came back where they started;
// the real ⇧F6 went one back. Consecutive repeats in the log (a region re-focusing inside itself) count
// once. Then a real drag of the IDE sidebar's edge, 80px to the right.
const presses = __NATIVE__;
await probe.settle();
const { regions, start, expected, log } = window.__s4.f6;
const steps = log.filter((region, i) => i === 0 || region !== log[i - 1]);
// One sidebar slot holds both workspaces' sidebars (the mode stack is inside it); its edge is the handle.
const slot = probe.q(".lc-window .sidebar-slot");
const handle = slot?.querySelector(":scope > .resize-handle");
const box = handle?.getBoundingClientRect();
window.__s4.sidebarBefore = slot ? Math.round(slot.getBoundingClientRect().width) : null;
// What the handle receives from the real drag, for step 08 to report (M2-L04: twice in eight runs the
// drag widened the sidebar by 3 px or collapsed it; which events arrived tells the probe from the app).
const events = window.__s4.dragEvents = [];
for (const type of ["pointerdown", "pointermove", "pointerup", "pointercancel", "lostpointercapture"]) {
  handle?.addEventListener(type, (event) => events.push([type === "pointermove" ? "m" : type, Math.round(event.clientX), event.buttons]), { capture: true });
}
// A first press on an inactive window only activates it (WKWebView does not accept the first mouse; see
// m1-s3/04), so a click in the title row's drag zone comes first, as a person's would.
const zone = probe.titleRow().drag;
return {
  presses: presses.map((press) => press.ok), regions, start, expected, log, steps, sidebar: window.__s4.sidebarBefore,
  native: box ? [
    { action: "click", x: zone.x, y: zone.y },
    { action: "drag", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2), dx: 80, dy: 0 },
  ] : [],
  pass: JSON.stringify(steps) === JSON.stringify(expected) && Boolean(box),
};

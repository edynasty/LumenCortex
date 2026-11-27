// Agents in front again at 820: the six tabs overflow the title row, so the All Tabs button shows. Then a
// real click on it, after one in the drag zone that activates the window (see 07).
const [key] = __NATIVE__;
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "agents", { timeout: 5000, label: "Agents in front" });
await probe.resize(820, 760);
const button = () => probe.q('.lc-window > .toolbar button[aria-haspopup="dialog"]');
await probe.wait(() => button(), { timeout: 3000, label: "All Tabs button" });
await probe.settle();
const list = probe.q(".lc-window > .toolbar .tabstrip-list");
const box = button().getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  key, label: button().getAttribute("aria-label"), overflow: list.scrollWidth - list.clientWidth,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: list.scrollWidth > list.clientWidth && innerWidth === 820,
};

// The real Return activated the one tab the filter left and closed the list. Then a real click on the
// button again, after one in the drag zone that activates the window (see 07).
const [enter] = __NATIVE__;
await probe.wait(() => !probe.exists(".all-tabs"), { timeout: 3000, label: "All Tabs closed" });
await probe.settle();
const selected = probe.tabs().find((tab) => tab.selected && document.getElementById(tab.id)?.closest(".lc-window > .toolbar"));
const box = probe.q('.lc-window > .toolbar button[aria-haspopup="dialog"]').getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  enter, selected: selected?.title,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: (selected?.title || "").startsWith("Charlie session tags"),
};

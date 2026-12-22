// The real Return activated the one tab the filter left and closed the list. Then a real click on the
// button again, after one in the drag zone that activates the window (see 07).
const [enter] = __NATIVE__;
// On a timeout, say what the page saw of the Return instead of failing blind (M2-L12).
const closed = await probe.wait(() => !probe.exists(".all-tabs"), { timeout: 3000, label: "All Tabs closed" }).then(() => true, () => false);
const returnSeen = window.__allTabsReturn ?? [];
if (!closed) {
  return {
    enter, returnSeen, focus: document.activeElement?.className ?? "", hasFocus: document.hasFocus(),
    rows: probe.qa('.all-tabs [role="option"]').map((el) => [el.textContent.trim(), el.getAttribute("aria-selected")]),
    pass: false,
  };
}
await probe.settle();
const selected = probe.tabs().find((tab) => tab.selected && document.getElementById(tab.id)?.closest(".lc-window > .toolbar"));
const box = probe.q('.lc-window > .toolbar button[aria-haspopup="dialog"]').getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  enter, selected: selected?.title, returnSeen,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: (selected?.title || "").startsWith("Charlie session tags"),
};

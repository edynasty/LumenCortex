// The real Return activated the tab the cursor was on, not the first one, and closed the list. Then a real
// ⌘K for the palette's command count (S4-IR-F02).
const [enter] = __NATIVE__;
await probe.wait(() => !probe.exists(".all-tabs"), { timeout: 3000, label: "All Tabs closed" });
await probe.settle();
const selected = probe.tabs().find((tab) => tab.selected && document.getElementById(tab.id)?.closest(".lc-window > .toolbar"));
// The drag zone for step 20's activating click, measured while no overlay covers the title row (the
// palette, open at step 20, would hide the row from elementFromPoint); 19–20 open no tab.
window.__s4.zone = probe.titleRow().drag;
return {
  enter: enter.ok, wanted: window.__s4.f01, selected: selected?.title, zone: window.__s4.zone.length,
  native: [{ action: "key", key: "k", modifiers: ["cmd"] }],
  pass: Boolean(window.__s4.f01) && (selected?.title || "").startsWith(window.__s4.f01) && window.__s4.zone.length > 0,
};

// @timeout 30000
// S4-IR-F01 in WebKit: a run streams (the fake model's "[slow]" reply, ~40 parts 250 ms apart) while All
// Tabs is open, so the strip's owner re-renders under the list. At 560 the strip overflows. The run is
// started from the New thread tab; then a real click in the drag zone (activates the window, see 07) and
// a real click on All Tabs.
await probe.resize(560, 900);
const stripTabs = () => probe.qa('.lc-window > .toolbar [role="tab"]').length;
probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer on the first tab" });
const before = stripTabs();
probe.type(".new-thread textarea", "[slow] probe all tabs while running");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
await probe.wait(() => stripTabs() === before + 1, { timeout: 10000, label: "run tab" });
await probe.wait(async () => (await probe.api.GetState()).activeRuns.length === 1, { timeout: 5000, label: "run active" });
await probe.settle();
const button = probe.q('.lc-window > .toolbar button[aria-haspopup="dialog"]');
const box = button?.getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  tabs: probe.qa('.lc-window > .toolbar [role="tab"]').length, button: Boolean(button),
  native: box ? [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ] : [],
  pass: Boolean(box),
};

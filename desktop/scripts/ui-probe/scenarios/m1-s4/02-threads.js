// @timeout 120000
// Five threads from the New thread tab over the fake model, so the strip has six tabs to filter and close.
// The focus is then put on the active tab, where Escape must give it back; then a real ⌘K (View >
// Command Palette, the native menu's accelerator).
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const TITLES = ["Alpha provider settings", "Bravo sqlite driver", "Charlie session tags", "Delta review diff", "Echo migration notes"];
for (const [index, title] of TITLES.entries()) {
  probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
  await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer on the first tab" });
  probe.type(".new-thread textarea", title);
  await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
  probe.click(".new-thread .send-btn");
  await probe.wait(() => probe.tabs().length === index + 2, { timeout: 10000, label: `tab for ${title}` });
  await probe.wait(async () => (await probe.api.GetState()).activeRuns.length === 0, { timeout: 20000, label: `${title} finished` });
}
await probe.settle();
const active = probe.q('.lc-window > .toolbar [role="tab"][aria-selected="true"]');
active.focus();
window.__s4 = { returnTo: active.id, titles: TITLES };
const tabs = probe.tabs();
return {
  tabs: tabs.map((tab) => tab.title), focused: document.activeElement?.id,
  native: [{ action: "key", key: "k", modifiers: ["cmd"] }],
  pass: tabs.length === 6 && TITLES.every((title) => tabs.some((tab) => (tab.title || "").startsWith(title))) && document.activeElement === active,
};

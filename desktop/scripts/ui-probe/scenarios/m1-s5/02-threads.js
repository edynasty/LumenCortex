// @timeout 60000
// Two finished threads over the fake model, so the Agents workspace has a conversation in the main pane
// and an inspector beside it while it moves.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const TITLES = ["Alpha motion check", "Bravo motion check"];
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
const root = probe.q(".lc-window");
return {
  tabs: probe.tabs().map((tab) => tab.title),
  reducedMotion: matchMedia("(prefers-reduced-motion: reduce)").matches,
  sidebar: root.classList.contains("has-sidebar"), inspector: root.classList.contains("has-inspector"),
  pass: probe.tabs().length === 3 && !matchMedia("(prefers-reduced-motion: reduce)").matches,
};

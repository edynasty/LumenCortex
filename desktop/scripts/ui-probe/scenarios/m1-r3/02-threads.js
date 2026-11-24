// @timeout 120000
// Five threads, five tabs after the New thread tab; one title long enough to need truncating.
await probe.wait(() => probe.exists('[role="tablist"]'), { timeout: 15000, label: "tab strip" });
const titles = ["R3 thread one", "R3 thread two", "R3 thread three with a deliberately long title for truncation", "R3 thread four", "R3 thread five"];
for (const [index, title] of titles.entries()) {
  probe.click(probe.qa('[role="tab"]')[0]);
  await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer on the first tab" });
  probe.type(".new-thread textarea", title);
  await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
  probe.click(".new-thread .send-btn");
  await probe.wait(() => probe.tabs().length === index + 2, { timeout: 10000, label: `tab ${index + 2}` });
  await probe.wait(async () => (await probe.api.GetState()).activeRuns.length === 0, { timeout: 20000, label: "run finished" });
}
await probe.settle();
const tabs = probe.tabs();
return { tabs, pass: tabs.length === 6 && tabs[5].selected };

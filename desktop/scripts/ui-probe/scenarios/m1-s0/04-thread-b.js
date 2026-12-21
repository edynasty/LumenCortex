// @timeout 30000
// AC-T-01: a second thread gets its own tab; the New thread tab kept no draft of the first.
probe.click(probe.qa('.tabstrip [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { label: "composer on the first tab" });
const leftover = probe.q(".new-thread textarea").value;
probe.type(".new-thread textarea", "probe thread B");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
await probe.wait(() => probe.tabs().length === 3, { timeout: 10000, label: "third tab" });
await probe.wait(async () => (await probe.api.GetState()).activeRuns.length === 0, { timeout: 20000, label: "run finished" });
const tabs = probe.tabs();
return { tabs, leftover, pass: leftover === "" && tabs.length === 3 && tabs[2].selected && tabs[2].title.startsWith("probe thread B") };

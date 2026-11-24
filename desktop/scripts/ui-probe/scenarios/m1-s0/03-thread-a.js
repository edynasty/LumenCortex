// @screenshot thread-a
// @timeout 30000
// AC-T-01, AC-A-02: submitting from the New thread tab creates a thread in its own tab; the first tab stays.
probe.type(".new-thread textarea", "probe thread A");
await probe.wait(() => !probe.q(".new-thread .send-btn").disabled, { label: "send enabled" });
probe.click(".new-thread .send-btn");
await probe.wait(() => probe.tabs().length === 2, { timeout: 10000, label: "second tab" });
await probe.wait(() => probe.exists(".msg-assistant"), { timeout: 20000, label: "assistant reply from the fake model" });
await probe.wait(async () => (await probe.api.GetState()).activeRuns.length === 0, { timeout: 20000, label: "run finished" });
await probe.settle();
const tabs = probe.tabs();
return {
  tabs, reply: probe.text(".msg-assistant"),
  pass: tabs.length === 2 && tabs[1].selected && tabs[1].title.startsWith("probe thread A") && !tabs[0].selected,
};

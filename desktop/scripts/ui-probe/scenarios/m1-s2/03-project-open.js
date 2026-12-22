// @screenshot project-open
// @timeout 30000
await probe.wait(() => probe.exists('[role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.settle();
const tabs = probe.tabs();
return { tabs, pass: tabs.length === 1 && tabs[0].selected };

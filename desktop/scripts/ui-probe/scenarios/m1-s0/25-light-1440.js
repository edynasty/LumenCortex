// @screenshot zh-light-1440
// @timeout 30000
// AC-V-01: the same window in the light theme.
await probe.wait(() => probe.exists('[role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.wait(() => probe.tabs().length >= 4, { timeout: 10000, label: "tabs restored after reload" });
await probe.settle();
return { theme: probe.theme(), tabs: probe.tabs().length, pass: probe.theme() === "light" };

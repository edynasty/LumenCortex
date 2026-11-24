// @screenshot r3-zh-light-1440
// @timeout 30000
// The same title row in the light theme.
await probe.wait(() => probe.exists('[role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.wait(() => probe.tabs().length >= 5, { timeout: 10000, label: "tabs restored after reload" });
await probe.settle();
const row = probe.titleRow();
return { theme: probe.theme(), row, pass: probe.theme() === "light" && row.height === 40 && row.maxCentreOffset <= 0.5 && row.drag.length >= 96 };

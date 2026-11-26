// @timeout 30000
// The project opens on its one tab; the activity bar holds work only (RC-DEL-03: Agents and Plugins are
// Settings panes now). Then a real ⌘, (File > Settings…, the native menu's accelerator).
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.settle();
const railPages = probe.qa("nav.rail .rail-items button").map((el) => el.getAttribute("aria-label"));
const retired = railPages.filter((name) => /^(智能体|Agents|插件|Plugins)\b/.test(name || ""));
const tabs = probe.tabs();
return {
  tabs, railPages, retired,
  native: [{ action: "key", key: "comma", modifiers: ["cmd"] }],
  pass: tabs.length === 1 && railPages.length > 0 && retired.length === 0,
};

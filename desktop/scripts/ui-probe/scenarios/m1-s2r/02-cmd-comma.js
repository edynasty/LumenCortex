// @timeout 30000
// The project opens on its one tab; the activity bar holds work only (RC-DEL-03: Agents and Plugins are
// Settings panes now). Then a real ⌘, (File > Settings…, the native menu's accelerator).
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.settle();
const railPages = probe.qa("nav.rail .rail-items button").map((el) => el.getAttribute("aria-label"));
// The rail keeps exactly the pages of work (DESIGN §7.6; module-2-agents DESIGN §3.1 added All Sessions,
// second). No \b after the Chinese names: a word boundary needs an ASCII word character beside it, so
// /^(智能体|插件)\b/ never matches a Chinese-only label and the check could not fail in the default Chinese
// UI (S2R-IR-F01). The count catches a fifth page of any name.
const RETIRED_RAIL = /^(智能体|Agents|插件|Plugins)(\s|\(|（|$)/;
const retired = railPages.filter((name) => RETIRED_RAIL.test(String(name || "").trim()));
const tabs = probe.tabs();
return {
  tabs, railPages, retired,
  native: [{ action: "key", key: "comma", modifiers: ["cmd"] }],
  pass: tabs.length === 1 && railPages.length === 4 && /^(全部会话|All sessions)/.test(String(railPages[1])) && retired.length === 0,
};

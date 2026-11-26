// @screenshot settings-tab
// The real ⌘, opened Settings as a tab, its panes in three groups with Agents and Plugins among them.
// Then a real ⌘F: no native menu item has the key, so it reaches the page's keymap.
const [comma] = __NATIVE__;
await probe.wait(() => probe.exists('.settings-page[role="region"]'), { timeout: 5000, label: "settings tab" });
await probe.settle();
const settingsTab = probe.tabs().find((tab) => /^(设置|Settings)/.test(tab.title || ""));
const panes = probe.qa(".settings-page .settings-nav-item").map((el) => el.textContent.trim());
const groups = probe.qa(".settings-page .settings-nav-group").length;
const has = (pattern) => panes.some((pane) => pattern.test(pane));
return {
  comma, settingsTab, panes, groups,
  native: [{ action: "key", key: "f", modifiers: ["cmd"] }],
  pass: Boolean(settingsTab?.selected) && groups === 3 && has(/^(智能体|Agents)/) && has(/^(插件|Plugins)/),
};

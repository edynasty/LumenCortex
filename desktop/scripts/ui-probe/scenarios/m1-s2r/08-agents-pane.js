// @screenshot agents-pane
// The second Escape left the Settings tab open: a tab is not a modal (⌘W closes it). Settings → Agents
// lists the agent catalog Core returns.
const [escape] = __NATIVE__;
await probe.sleep(200);
const settingsTab = probe.tabs().find((tab) => /^(设置|Settings)/.test(tab.title || ""));
const stillOpen = Boolean(settingsTab?.selected) && probe.exists('.settings-page[role="region"]');
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => /^(智能体|Agents)/.test(el.textContent.trim())));
await probe.wait(() => probe.qa(".settings-page .agents-row:not(.is-add)").length > 0, { timeout: 8000, label: "agent rows" });
await probe.settle();
const rows = probe.qa(".settings-page .agents-row:not(.is-add) .agents-row-name").map((el) => el.textContent.trim());
// Built-in agents show their names in the interface language (问答 for Ask), so the rows are matched to
// Core's catalog by count.
const core = (await probe.api.GetAgents()).agents.map((agent) => ({ id: agent.id, name: agent.name }));
return {
  escape, stillOpen, rows, core,
  pass: stillOpen && core.length > 0 && rows.length === core.length && rows.every(Boolean),
};

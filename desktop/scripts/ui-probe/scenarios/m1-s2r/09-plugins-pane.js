// @screenshot plugins-pane
// Settings → Plugins lists the plugins Core reports, each with its activity-bar switch.
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => /^(插件|Plugins)/.test(el.textContent.trim())));
await probe.wait(() => probe.exists(".settings-page .plugin-row"), { timeout: 8000, label: "plugin rows" });
await probe.settle();
const rows = probe.qa(".settings-page .plugin-row .plugin-title strong").map((el) => el.textContent.trim());
const core = (await probe.api.Plugins()).plugins.map((plugin) => plugin.manifest.name);
const switches = probe.qa('.settings-page .plugin-row [role="switch"]').length;
return {
  rows, core, switches,
  pass: core.length > 0 && rows.length === core.length && core.every((name) => rows.includes(name)),
};

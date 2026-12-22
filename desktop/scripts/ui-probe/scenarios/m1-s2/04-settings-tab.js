// @screenshot settings-tab
// @timeout 20000
// With a project open, the same command makes Settings a tab; a region holds it and no dialog opens.
probe.menu("settings");
await probe.wait(() => probe.exists('[role="region"][aria-label="设置"], [role="region"][aria-label="Settings"]'), { label: "settings region" });
await probe.settle();
const tabs = probe.tabs();
const settingsTab = tabs.find((t) => /^(设置|Settings)/.test(t.title || ""));
const dialogs = probe.qa('[role="dialog"]').filter((el) => !el.closest("[hidden]") && el.closest(".modal-layer")?.hidden !== true).map((el) => el.getAttribute("aria-label"));
return { tabs, settingsSelected: Boolean(settingsTab && settingsTab.selected), dialogs, pass: Boolean(settingsTab && settingsTab.selected) && dialogs.length === 0 };

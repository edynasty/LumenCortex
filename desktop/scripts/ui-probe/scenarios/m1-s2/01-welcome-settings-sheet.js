// @screenshot welcome-settings-sheet
// No project is open (a fresh run home has no recent projects): the welcome screen shows, and the
// Settings command opens the sheet, not a tab. Then the Models pane is chosen and the sheet closed.
await probe.wait(() => probe.exists(".lc-window.is-welcome"), { timeout: 20000, label: "welcome screen" });
await probe.settle();
const before = { tabStrip: probe.exists('[role="tablist"]'), welcome: probe.exists(".lc-window.is-welcome") };
probe.menu("settings");
const sheet = await probe.wait(() => probe.qa('[role="dialog"]').find((el) => /^(设置|Settings)$/.test(el.getAttribute("aria-label") || "") && !el.closest("[hidden]")), { label: "settings sheet" });
await probe.settle();
const sheetShown = Boolean(sheet);
const tabsAfterOpen = probe.exists('[role="tablist"]');
probe.click(probe.qa(".settings-sheet .settings-nav-item").find((el) => /^(模型|Models)/.test(el.textContent.trim())));
await probe.wait(() => probe.qa(".settings-sheet .settings-nav-item.is-selected").some((el) => /^(模型|Models)/.test(el.textContent.trim())), { label: "models pane" });
const modelsPane = probe.qa(".settings-sheet .settings-nav-item.is-selected").map((el) => el.textContent.trim());
probe.click(probe.q(".settings-sheet .settings-head button"));
await probe.wait(() => !probe.qa('[role="dialog"]').some((el) => /^(设置|Settings)$/.test(el.getAttribute("aria-label") || "") && el.getAttribute("aria-modal") === "true" && !el.closest("[hidden]") && el.closest(".modal-layer")?.hidden !== true), { label: "sheet closed" });
return { before, sheetShown, tabsAfterOpen, modelsPane, tabsAfterClose: probe.exists('[role="tablist"]'), pass: before.welcome && !before.tabStrip && sheetShown && !tabsAfterOpen && modelsPane.length === 1 };

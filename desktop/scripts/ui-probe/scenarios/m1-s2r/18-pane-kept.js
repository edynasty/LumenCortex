// @screenshot pane-kept
// The real ⌘, brought the open Settings tab to the front, still on Shortcuts (M1S3-IR-O10, P8).
const [comma] = __NATIVE__;
const settingsTab = () => probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
await probe.wait(() => settingsTab()?.getAttribute("aria-selected") === "true", { label: "settings tab in front" });
await probe.settle();
const pane = probe.text(".settings-page .settings-head h3");
const settingsTabs = probe.qa('.lc-window > .toolbar [role="tab"]').filter((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || "")).length;
return {
  comma, pane, settingsTabs,
  pass: /^(快捷键|Keyboard shortcuts)$/.test(pane || "") && settingsTabs === 1,
};

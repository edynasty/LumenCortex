// @screenshot draft-reopened
// The real ⌘, opened Settings again, on General: the edit is still 9 with the same marks, not the saved
// value. Then a real ⌃⌘2 brings the IDE to the front.
const [comma] = __NATIVE__;
const sel = '.settings-page [data-setting="general.concurrency"]';
const settingsTab = () => probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
await probe.wait(() => settingsTab()?.getAttribute("aria-selected") === "true", { label: "settings tab open" });
await probe.wait(() => probe.exists(`${sel} .concurrency-input`), { label: "concurrency field" });
await probe.settle();
const tab = settingsTab();
const state = {
  pane: probe.text(".settings-page .settings-head h3"),
  value: probe.q(`${sel} .concurrency-input`).value,
  nav: probe.qa(".settings-page .settings-nav-item").filter((el) => el.querySelector(".draft-mark")).map((el) => el.textContent.trim()),
  tabName: tab.getAttribute("aria-label"),
  bar: probe.text(`${sel} .draft-bar-status`),
};
return {
  comma, ...state,
  native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }],
  pass: /^(通用|General)$/.test(state.pane || "") && state.value === "9" && state.nav.length === 1
    && /(未保存的修改|Unsaved changes)/.test(state.tabName || "") && /(未保存的修改|Unsaved changes)/.test(state.bar || ""),
};

// @screenshot draft-ide
// Settings in the IDE's editor group holds the same draft: 9, the General item marked, the editor tab
// named and dotted unsaved. Then a real ⌃⌘1 brings Agents back.
const [comma] = __NATIVE__;
const sel = '.ide-settings-slot .settings-page [data-setting="general.concurrency"]';
const editorTab = () => probe.qa('.ide-tabs-list [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
await probe.wait(() => editorTab()?.getAttribute("aria-selected") === "true", { label: "settings editor open" });
await probe.wait(() => probe.exists(`${sel} .concurrency-input`), { label: "concurrency field in the IDE" });
await probe.settle();
const tab = editorTab();
const state = {
  value: probe.q(`${sel} .concurrency-input`).value,
  nav: probe.qa(".ide-settings-slot .settings-nav-item").filter((el) => el.querySelector(".draft-mark")).map((el) => el.textContent.trim()),
  tabName: tab.getAttribute("aria-label"),
  tabDot: Boolean(tab.querySelector(".draft-mark")),
};
return {
  comma, ...state,
  native: [{ action: "key", key: "1", modifiers: ["ctrl", "cmd"] }],
  pass: state.value === "9" && state.nav.length === 1 && /(未保存的修改|Unsaved changes)/.test(state.tabName || "") && state.tabDot,
};

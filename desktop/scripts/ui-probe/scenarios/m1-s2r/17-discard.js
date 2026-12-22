// The real ⌃⌘1 brought Agents back with Settings its active tab. Discard on the save bar: the saved
// value again and no marks anywhere. Then, for M1S3-IR-O10 (acceptance §3.4 P8): Settings goes to
// Shortcuts, another tab is activated, and a real ⌘, returns to the Settings tab.
const [key] = __NATIVE__;
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
const titleTabs = () => probe.qa('.lc-window > .toolbar [role="tab"]');
const settingsTab = () => titleTabs().find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
await probe.wait(() => front("agents") && settingsTab()?.getAttribute("aria-selected") === "true", { label: "Agents with Settings in front" });
const sel = '.settings-page [data-setting="general.concurrency"]';
probe.click(probe.qa(`${sel} .draft-bar button`).find((el) => /^(放弃|Discard)$/.test(el.textContent.trim())));
await probe.wait(() => !probe.exists(`${sel} .draft-bar.is-dirty`), { label: "draft discarded" });
const discarded = {
  value: probe.q(`${sel} .concurrency-input`).value,
  marks: probe.qa(".lc-window .draft-mark").length,
  tabName: settingsTab().getAttribute("aria-label"),
};
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => /^(快捷键|Keyboard shortcuts)$/.test(el.textContent.trim())));
await probe.wait(() => probe.exists(".settings-page .shortcuts-table"), { label: "shortcuts pane" });
const other = titleTabs().find((el) => el !== settingsTab());
probe.click(other);
await probe.wait(() => settingsTab()?.getAttribute("aria-selected") === "false", { label: "another tab active" });
return {
  key, discarded, other: other.getAttribute("aria-label"),
  native: [{ action: "key", key: "comma", modifiers: ["cmd"] }],
  pass: discarded.value === window.__s2rSaved && discarded.marks === 0 && !/(未保存的修改|Unsaved changes)/.test(discarded.tabName || ""),
};

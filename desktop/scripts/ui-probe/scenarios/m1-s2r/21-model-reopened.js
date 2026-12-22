// @screenshot model-reopened
// The real ⌘, opened Settings on General, with Models & providers marked and the tab named unsaved.
// There the provider form is back with the edit.
const [comma] = __NATIVE__;
const settingsTab = () => probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
const navItem = (name) => probe.qa(".settings-page .settings-nav-item").find((el) => name.test(el.textContent.trim()));
const models = /^(模型与提供商|Models & providers)$/;
const nameField = () => probe.qa(".settings-page .provider-form input").find((el) => /^(显示名称|Display name)/.test(el.labels?.[0]?.textContent.trim() || ""));
await probe.wait(() => settingsTab()?.getAttribute("aria-selected") === "true", { label: "settings tab open" });
await probe.settle();
const reopened = {
  pane: probe.text(".settings-page .settings-head h3"),
  marks: probe.qa(".settings-page .settings-nav-item").filter((el) => el.querySelector(".draft-mark")).map((el) => el.textContent.trim()),
  tabName: settingsTab().getAttribute("aria-label"),
};
probe.click(navItem(models));
await probe.wait(() => Boolean(nameField()), { label: "form restored after reopening" });
await probe.settle();
const value = nameField().value;
return {
  comma, reopened, value,
  pass: /^(通用|General)$/.test(reopened.pane || "") && reopened.marks.length === 1 && models.test(reopened.marks[0])
    && /(未保存的修改|Unsaved changes)/.test(reopened.tabName || "") && value === "Probe EU",
};

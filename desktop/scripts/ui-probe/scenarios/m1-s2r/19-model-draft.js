// AC-G-03 as written: an unsaved edit in the model pane. Models & providers, the provider's Edit, a new
// display name (set in the field directly, as in step 12). General and back: the Models pane unmounts
// and mounts again and the form comes back with the edit, because the provider form is a draft editor of
// its own (module-1-shell DESIGN §7.3). Only Models & providers is marked. Then a real ⌘W.
const navItem = (name) => probe.qa(".settings-page .settings-nav-item").find((el) => name.test(el.textContent.trim()));
const models = /^(模型与提供商|Models & providers)$/;
const nameField = () => probe.qa(".settings-page .provider-form input").find((el) => /^(显示名称|Display name)/.test(el.labels?.[0]?.textContent.trim() || ""));
const editButton = () => probe.qa(".settings-page button").find((el) => /^(编辑|Edit)$/.test(el.getAttribute("aria-label") || ""));
probe.click(navItem(models));
await probe.wait(() => Boolean(editButton()), { label: "provider edit button" });
probe.click(editButton());
await probe.wait(() => Boolean(nameField()), { label: "provider form" });
const before = nameField().value;
probe.type(nameField(), "Probe EU");
await probe.wait(() => probe.exists(".settings-page .provider-form .draft-bar.is-dirty"), { label: "form draft" });
probe.click(navItem(/^(通用|General)$/));
await probe.wait(() => !probe.exists(".settings-page .provider-form"), { label: "Models unmounted" });
probe.click(navItem(models));
await probe.wait(() => Boolean(nameField()), { label: "form restored" });
await probe.settle();
const marks = probe.qa(".settings-page .settings-nav-item").filter((el) => el.querySelector(".draft-mark")).map((el) => el.textContent.trim());
window.__s2rProviderName = before;
return {
  before, value: nameField().value, marks,
  native: [{ action: "key", key: "w", modifiers: ["cmd"] }],
  pass: before !== "Probe EU" && nameField().value === "Probe EU" && marks.length === 1 && models.test(marks[0]),
};

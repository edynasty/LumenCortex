// @screenshot provider-edit
// S2R-IR-F02: the API Key section is view mode only. With the provider selected and no form open the
// section is there; the provider's Edit opens the form, and the section is gone, so a saved key cannot be
// written over by the form's environment-variable name. The capture shows the open form.
const section = () => probe.qa(".settings-page .provider-credential").length;
const editButton = () => probe.qa(".settings-page button").find((el) => /^(编辑|Edit)$/.test(el.getAttribute("aria-label") || ""));
const before = section();
probe.click(editButton());
await probe.wait(() => probe.exists(".settings-page .provider-form"), { label: "provider form" });
await probe.settle();
const editing = section();
return {
  before, editing,
  pass: before === 1 && editing === 0,
};

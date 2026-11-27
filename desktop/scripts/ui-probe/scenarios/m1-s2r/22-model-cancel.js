// Cancel, the form's Discard: the form closes, the provider keeps its saved name, and no unsaved mark is
// left anywhere (AC-G-03).
const settingsTab = () => probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
probe.click(probe.qa(".settings-page .provider-form .draft-bar button").find((el) => /^(取消|Cancel)$/.test(el.textContent.trim())));
await probe.wait(() => !probe.exists(".settings-page .provider-form"), { label: "form closed" });
await probe.settle();
const after = {
  marks: probe.qa(".lc-window .draft-mark").length,
  tabName: settingsTab().getAttribute("aria-label"),
  listed: probe.text(".settings-page") || "",
};
return {
  marks: after.marks, tabName: after.tabName,
  pass: after.marks === 0 && !/(未保存的修改|Unsaved changes)/.test(after.tabName || "")
    && after.listed.includes(window.__s2rProviderName) && !after.listed.includes("Probe EU"),
};

// @screenshot shortcuts-pane
// @timeout 20000
// The read-only shortcuts pane lists Close tab with ⌘W.
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => /^(快捷键|Keyboard shortcuts)/.test(el.textContent.trim())));
await probe.wait(() => probe.exists(".settings-page .shortcuts-table"), { label: "shortcuts table" });
await probe.settle();
const row = probe.qa(".shortcuts-table tr").find((tr) => /^(关闭标签页|Close tab)/.test(tr.textContent.trim()));
const keys = row ? row.querySelector("kbd")?.textContent : null;
return { keys, pass: Boolean(keys && keys.includes("⌘W")) };

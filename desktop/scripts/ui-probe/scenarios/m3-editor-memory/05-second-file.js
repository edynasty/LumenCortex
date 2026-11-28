// @timeout 60000
// README.md open too: a second model in the same editor.
const item = (name) => probe.qa('[role="treeitem"]').find((el) => el.querySelector(".ide-tree-name")?.textContent === name);
item("README.md").dispatchEvent(new MouseEvent("dblclick", { bubbles: true, cancelable: true, view: window }));
await probe.wait(() => probe.qa(".code-view-host[data-ready] .view-line").some((el) => el.textContent.replace(/\u00a0/g, " ").includes("Fixture project")), { timeout: 15000, label: "README text" });
await probe.settle();
const from = Date.now();
await probe.sleep(8000);
return { from, to: Date.now(), pass: true };

// @timeout 60000
// util.ts kept open and coloured: the editor is ready.
const item = (name) => probe.qa('[role="treeitem"]').find((el) => el.querySelector(".ide-tree-name")?.textContent === name);
probe.click(item("src"));
await probe.wait(() => item("lib"), { timeout: 10000, label: "lib row" });
probe.click(item("lib"));
await probe.wait(() => item("util.ts"), { timeout: 10000, label: "util.ts row" });
item("util.ts").dispatchEvent(new MouseEvent("dblclick", { bubbles: true, cancelable: true, view: window }));
const tokens = () => new Set(probe.qa(".code-view-host .view-line span span").map((s) => s.className.split(" ")[0]).filter((c) => c.startsWith("mtk"))).size;
await probe.wait(() => tokens() >= 3, { timeout: 30000, label: "coloured" });
await probe.settle();
const from = Date.now();
await probe.sleep(8000);
return { from, to: Date.now(), tokens: tokens(), pass: tokens() >= 3 };

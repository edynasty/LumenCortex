// @timeout 30000
// README.md is kept open too, so util.ts goes to the background. Then util.ts is changed on disk by a
// shell (a real PTY started through the app's terminal binding), outside the editor.
const item = (name) => probe.qa('[role="treeitem"]').find((el) => el.querySelector(".ide-tree-name")?.textContent === name);
probe.click(item("README.md"));
item("README.md").dispatchEvent(new MouseEvent("dblclick", { bubbles: true, cancelable: true, view: window }));
await probe.wait(() => probe.qa(".code-view-host[data-ready] .view-line").some((el) => el.textContent.replace(/\u00a0/g, " ").includes("Fixture project")), { timeout: 15000, label: "README text" });
const id = await probe.api.TerminalStart(__PROJECT__, 100, 24);
await probe.api.TerminalWrite(id, "printf 'export const add = (a: number, b: number) => a + b; // changed on disk\\n' > src/lib/util.ts\r");
const changed = await probe.wait(async () => {
  const read = await probe.api.ReadWorkspaceFile("src/lib/util.ts");
  return read.file?.content.includes("changed on disk") ? read.file : null;
}, { timeout: 10000, label: "Core reads the change" });
await probe.api.TerminalClose(id);
window.__m3e.changed = changed.content;
return {
  tabs: probe.tabs().filter((t) => t.title).map((t) => t.title),
  revision: changed.revision,
  pass: changed.content.includes("changed on disk"),
};

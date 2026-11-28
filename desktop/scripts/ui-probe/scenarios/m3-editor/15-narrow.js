// @screenshot editor-light-560
// @timeout 20000
// At 560 wide the editor head keeps its breadcrumbs, read-only badge and actions inside the group. And no
// extension host was started over the whole run (C6): VS Code's web-worker host lives in an iframe, and
// there is none in the page.
await probe.resize(560, 800);
await probe.settle();
const group = probe.q(".ide-group")?.getBoundingClientRect();
const head = [".ide-editor-scope", ".ide-editor-actions"].map((sel) => ({ sel, rect: probe.rect(sel) }));
const inside = head.every(({ rect }) => !rect || (rect.x >= group.left - 0.5 && rect.x + rect.width <= group.right + 0.5));
const iframes = probe.qa("iframe").map((frame) => frame.getAttribute("src") || "(no src)");
return {
  group: { left: Math.round(group.left), right: Math.round(group.right) }, head, iframes,
  pass: inside && !iframes.some((src) => src.includes("ExtensionHost")),
};

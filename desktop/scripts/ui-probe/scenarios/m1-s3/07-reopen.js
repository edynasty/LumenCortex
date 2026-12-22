// ⇧⌘T brought README.md back. Then Source Control with a real ⌃⇧G: not a menu accelerator but the page's
// key map, so a real click in the editor's empty space first makes the window key, as a person's would.
const [key] = __NATIVE__;
await probe.wait(() => probe.qa('.ide-tabs-list [role="tab"]').some((el) => el.textContent.trim().startsWith("README.md")), { timeout: 3000, label: "README.md reopened" });
const group = probe.q(".ide-group").getBoundingClientRect();
return {
  key,
  native: [{ action: "click", x: group.left + group.width / 2, y: group.bottom - 30 }, { action: "key", key: "g", modifiers: ["ctrl", "shift"] }],
  pass: true,
};

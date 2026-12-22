// @timeout 30000
// Text typed into the cell and not saved (the cell says so), then a real ⌘[: the page's Back binding,
// with the focus still in the cell, so the cell is never blurred and nothing is saved (DESIGN §15.4).
const api = probe.api;
const stored = JSON.parse(localStorage.getItem("lcx-probe-m2a8"));
probe.type(".notebook-view .nb-cell textarea", "print(6 * 7)\nprint('not saved')");
await probe.wait(() => probe.exists(".notebook-view .nb-cell-dirty"), { label: "unsaved mark" });
const before = await api.ExecutionNotebook(stored.session, stored.notebook);
localStorage.setItem("lcx-probe-m2a8", JSON.stringify({ ...stored, version: before.version }));
const focused = document.activeElement?.classList.contains("nb-cell-source") ?? false;
return {
  version: before.version, focused,
  native: [{ action: "key", key: "leftbracket", modifiers: ["cmd"] }],
  pass: focused && before.document.cells[0].source === "print(6 * 7)",
};

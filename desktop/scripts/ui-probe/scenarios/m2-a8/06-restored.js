// @screenshot notebook-restored
// @timeout 30000
// Back on the Notebook (real ⌘]): the same notebook, the cell shows the unsaved text with its Unsaved mark,
// the output of the last run is still there, and Core still holds the saved text at the same version.
const api = probe.api;
const stored = JSON.parse(localStorage.getItem("lcx-probe-m2a8"));
await probe.wait(() => probe.exists(".notebook-view .nb-cell textarea"), { timeout: 10000, label: "view back" });
await probe.settle();
const shown = probe.q('.page-bar [role="radio"][aria-checked="true"]')?.getAttribute("aria-label");
const value = probe.q(".notebook-view .nb-cell textarea").value;
const dirty = probe.q(".notebook-view .nb-cell-dirty")?.textContent ?? "";
const output = probe.q(".notebook-view .nb-cell-outputs")?.textContent ?? "";
const doc = await api.ExecutionNotebook(stored.session, stored.notebook);
return {
  shown, value, dirty, output, version: doc.version,
  pass: shown === "Notebook" && value === "print(6 * 7)\nprint('not saved')" && dirty === "未保存" && /\b42\b/.test(output)
    && doc.version === stored.version && doc.document.cells[0].source === "print(6 * 7)",
};

// @timeout 30000
// The mouse left the cell: Core accepted the text at the version the page read and moved the version on by
// one, and the conversation is in front. Back on the Notebook, the cell shows Core's text with no Unsaved
// mark: nothing of the earlier draft is left over.
const api = probe.api;
const stored = JSON.parse(localStorage.getItem("lcx-probe-m2a8"));
const doc = await probe.wait(async () => {
  const value = await api.ExecutionNotebook(stored.session, stored.notebook);
  return value.version > stored.version ? value : null;
}, { timeout: 10000, label: "saved in Core" });
await probe.wait(() => !probe.exists(".notebook-view"), { label: "conversation" });
const shown = probe.q('.page-bar [role="radio"][aria-checked="true"]')?.getAttribute("aria-label");
probe.click(probe.q('.page-bar [role="radio"][aria-label="Notebook"]'));
await probe.wait(() => probe.exists(".notebook-view .nb-cell textarea"), { timeout: 10000, label: "view again" });
const value = probe.q(".notebook-view .nb-cell textarea").value;
const dirty = probe.exists(".notebook-view .nb-cell-dirty");
return {
  shown, version: doc.version, source: doc.document.cells[0].source, value, dirty,
  pass: shown === "对话" && doc.version === stored.version + 1 && doc.document.cells[0].source === "print(6 * 7)\nprint('not saved')"
    && value === doc.document.cells[0].source && !dirty,
};

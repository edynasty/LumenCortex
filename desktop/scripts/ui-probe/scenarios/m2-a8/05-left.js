// @timeout 30000
// The real ⌘[ went back one step of the tab's history, to the conversation. Core's document is the same
// version with the same text: leaving the view wrote nothing. Then a real ⌘] returns to the Notebook.
const api = probe.api;
const stored = JSON.parse(localStorage.getItem("lcx-probe-m2a8"));
await probe.wait(() => !probe.exists(".notebook-view"), { timeout: 5000, label: "view left" });
const shown = probe.q('.page-bar [role="radio"][aria-checked="true"]')?.getAttribute("aria-label");
const doc = await api.ExecutionNotebook(stored.session, stored.notebook);
return {
  shown, version: doc.version, source: doc.document.cells[0].source,
  native: [{ action: "key", key: "rightbracket", modifiers: ["cmd"] }],
  pass: shown === "对话" && doc.version === stored.version && doc.document.cells[0].source === "print(6 * 7)",
};

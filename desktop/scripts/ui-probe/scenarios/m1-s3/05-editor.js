// The click opened README.md as a preview editor (italic title) with its breadcrumb. Its text is not
// shown: reading files needs Core's host file capability (CORE-REQ-02), and the editor says so. Then a
// real ⌘W (File > Close Tab): in the IDE it closes the active editor, not the window.
const [activate, click] = __NATIVE__;
await probe.wait(() => probe.qa('.ide-tabs-list [role="tab"]').length === 1, { timeout: 3000, label: `one editor (click: ${JSON.stringify(click)})` });
await probe.settle();
const tab = probe.q('.ide-tabs-list [role="tab"]');
const note = probe.text(".ide-group .ide-blocked") ?? "";
return {
  activate, click, title: tab.textContent.trim(), preview: tab.classList.contains("is-preview"), crumbs: probe.text(".ide-group .ide-crumbs"), note,
  native: [{ action: "key", key: "w", modifiers: ["cmd"] }],
  pass: tab.textContent.trim().startsWith("README.md") && tab.classList.contains("is-preview") && note.includes("CORE-REQ-02"),
};

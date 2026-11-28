// @timeout 60000
// The click opened README.md as a preview editor (italic title) with its breadcrumb. Its text is what
// Core read, in the read-only editor (slice I3-E1, CORE-REQ-02 host file read; before it the editor said
// the capability was missing). The first open loads the editor. Then a real ⌘W (File > Close Tab): in
// the IDE it closes the active editor, not the window.
const [activate, click] = __NATIVE__;
await probe.wait(() => probe.qa('.ide-tabs-list [role="tab"]').length === 1, { timeout: 3000, label: `one editor (click: ${JSON.stringify(click)})` });
const lines = () => probe.qa(".code-view-host[data-ready] .view-line")
  .sort((a, b) => parseFloat(a.style.top) - parseFloat(b.style.top))
  .map((el) => el.textContent.replace(/\u00a0/g, " "));
await probe.wait(() => lines().some((l) => l.startsWith("# Fixture project")), { timeout: 45000, label: "README.md text" });
await probe.settle();
const tab = probe.q('.ide-tabs-list [role="tab"]');
const core = await probe.api.ReadWorkspaceFile("README.md");
const shown = lines().join("\n").replace(/\s+$/, "");
const input = probe.q(".code-view-host textarea");
return {
  activate, click, title: tab.textContent.trim(), preview: tab.classList.contains("is-preview"), crumbs: probe.text(".ide-group .ide-crumbs"),
  shown, inputLabel: input?.getAttribute("aria-label"),
  native: [{ action: "key", key: "w", modifiers: ["cmd"] }],
  pass: tab.textContent.trim().startsWith("README.md") && tab.classList.contains("is-preview")
    && shown === core.file.content.replace(/\s+$/, "") && input?.getAttribute("aria-label") === "README.md（只读）",
};

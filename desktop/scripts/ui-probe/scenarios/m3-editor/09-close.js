// @timeout 15000
// ⌘W from inside the editor closed LC's editor tab (util.ts), not the window; README.md is in front.
const editorTabs = () => probe.qa('[role="tab"]').filter((el) => el.closest(".ide-group"));
await probe.wait(() => editorTabs().length === window.__m3e.tabsBefore - 1, { timeout: 5000, label: "one editor tab fewer" });
await probe.wait(() => probe.qa(".code-view-host[data-ready] .view-line").some((el) => el.textContent.replace(/\u00a0/g, " ").includes("Fixture project")), { timeout: 10000, label: "README in front" });
return {
  tabs: editorTabs().map((el) => el.getAttribute("aria-label") || el.textContent),
  visible: document.visibilityState,
  pass: document.visibilityState === "visible" && !editorTabs().some((el) => (el.getAttribute("aria-label") || "").startsWith("util.ts")),
};

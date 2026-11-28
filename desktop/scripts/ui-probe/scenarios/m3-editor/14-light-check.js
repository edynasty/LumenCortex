// @screenshot editor-light-1440
// @timeout 60000
// After the reload the IDE is in front with its editors (IDE mode has no title-row tab strip, so the mode
// switch is the readiness mark); README.md shows in VS Code's light theme.
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { timeout: 20000, label: "IDE restored" });
await probe.resize(1440, 900);
const tab = () => probe.qa('[role="tab"]').filter((el) => el.closest(".ide-group")).find((el) => (el.getAttribute("aria-label") || el.textContent).startsWith("README.md"));
await probe.wait(tab, { timeout: 10000, label: "README tab restored" });
probe.click(tab());
await probe.wait(() => probe.qa(".code-view-host[data-ready] .view-line").some((el) => el.textContent.replace(/\u00a0/g, " ").includes("Fixture project")), { timeout: 45000, label: "README text" });
await probe.settle();
const editor = probe.q(".code-view-host .monaco-editor");
const bg = getComputedStyle(probe.q(".code-view-host .monaco-editor-background")).backgroundColor;
return {
  theme: probe.theme(), editorClass: editor.className, bg,
  tabs: probe.qa('[role="tab"]').filter((el) => el.closest(".ide-group")).map((el) => el.getAttribute("aria-label") || el.textContent),
  pass: probe.theme() === "light" && /\bvs\b/.test(editor.className) && !editor.className.includes("vs-dark"),
};

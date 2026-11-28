// @screenshot read-only-hint
// @timeout 15000
// The typed "x" changed nothing; VS Code's read-only hint says why. Then a real ⌘F.
const message = "编辑与保存需要 Core 的宿主写入，尚未授权。";
const shownHint = await probe.wait(() => probe.text(".code-view-host .monaco-editor-overlaymessage") === message, { timeout: 5000, label: "read-only hint" }).then(() => true, () => false);
const first = probe.qa(".code-view-host .view-line").sort((a, b) => parseFloat(a.style.top) - parseFloat(b.style.top))[0].textContent.replace(/\u00a0/g, " ");
const core = await probe.api.ReadWorkspaceFile("src/lib/util.ts");
return {
  hint: probe.text(".code-view-host .monaco-editor-overlaymessage"),
  first, nativeResults: __NATIVE__,
  focus: document.activeElement?.className || document.activeElement?.tagName,
  focusInEditor: Boolean(document.activeElement?.closest(".code-view-host")),
  native: [{ action: "key", key: "f", modifiers: ["cmd"] }],
  pass: shownHint && first === window.__m3e.firstLine && core.file.content === window.__m3e.changed,
};

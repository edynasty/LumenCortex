// @screenshot editor-dark-1440
// @timeout 60000
// A double-click in the Explorer keeps src/lib/util.ts open. Its text is what Core read, in TextMate
// colours, in a read-only VS Code editor; the first open loads the editor (time recorded).
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { timeout: 5000, label: "IDE in front" });
const item = (name) => probe.qa('[role="treeitem"]').find((el) => el.querySelector(".ide-tree-name")?.textContent === name);
await probe.wait(() => item("src"), { timeout: 10000, label: "src row" });
probe.click(item("src"));
await probe.wait(() => item("lib"), { timeout: 10000, label: "lib row" });
probe.click(item("lib"));
await probe.wait(() => item("util.ts"), { timeout: 10000, label: "util.ts row" });
const started = performance.now();
probe.click(item("util.ts"));
item("util.ts").dispatchEvent(new MouseEvent("dblclick", { bubbles: true, cancelable: true, view: window }));
const lines = () => probe.qa(".code-view-host[data-ready] .view-line")
  .sort((a, b) => parseFloat(a.style.top) - parseFloat(b.style.top))
  .map((el) => el.textContent.replace(/\u00a0/g, " "));
await probe.wait(() => lines().some((l) => l.includes("export const add")), { timeout: 45000, label: "util.ts text" });
const firstOpenMs = Math.round(performance.now() - started);
// TextMate colours arrive from its worker after the text is shown.
const tokenClasses = () => new Set(probe.qa(".code-view-host .view-line span span").map((s) => s.className.split(" ")[0]).filter((c) => c.startsWith("mtk")));
await probe.wait(() => tokenClasses().size >= 3, { timeout: 10000, label: "TextMate colours" });
const colouredMs = Math.round(performance.now() - started);
await probe.settle();
const core = await probe.api.ReadWorkspaceFile("src/lib/util.ts");
const shown = lines().join("\n").replace(/\s+$/, "");
const tokens = tokenClasses();
const editor = probe.q(".code-view-host .monaco-editor");
const input = probe.q(".code-view-host textarea");
window.__m3e = { coreText: core.file.content };
return {
  firstOpenMs, colouredMs, shown, coreRevision: core.file.revision,
  tokenClasses: [...tokens],
  editorClass: editor.className,
  inputLabel: input?.getAttribute("aria-label"),
  badge: probe.text(".ide-editor-scope"),
  // WKWebView keeps no resource timing for wails:// URLs; Vite's preload tags and VS Code's worker
  // environment show the editor's chunk arrived with this open.
  loaded: { engine: [...document.querySelectorAll('link[href*="/assets/engine-"], script[src*="/assets/engine-"]')].map((el) => (el.href || el.src).replace(/^.*\/assets\//, "")), monacoEnvironment: typeof window.MonacoEnvironment },
  pass: shown === core.file.content.replace(/\s+$/, "") && tokens.size >= 3 && editor.className.includes("vs-dark")
    && input?.getAttribute("aria-label") === "src/lib/util.ts（只读）" && typeof window.MonacoEnvironment === "object",
};

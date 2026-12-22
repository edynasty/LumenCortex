// @timeout 30000
// Before any file is opened the editor's chunk is not loaded (C3): Vite adds no preload tag for
// engine-*, and VS Code's worker environment is not set. (WKWebView keeps no resource timing for
// wails:// URLs, so the DOM is the evidence.) Then a real ⌃⌘2 (View > IDE) brings the IDE forward.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const engine = [...document.querySelectorAll('link[href*="/assets/engine-"], script[src*="/assets/engine-"]')].map((el) => el.href || el.src);
return {
  theme: probe.theme(),
  engine, monacoEnvironment: typeof window.MonacoEnvironment,
  native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }],
  pass: engine.length === 0 && typeof window.MonacoEnvironment === "undefined" && probe.theme() === "dark",
};

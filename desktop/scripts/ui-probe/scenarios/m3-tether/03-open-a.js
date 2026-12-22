// @timeout 30000
// A is brought to the front in Agents from the sidebar; then a real ⌃⌘2 (View > IDE) brings the IDE forward.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
window.__m3t = JSON.parse(localStorage.getItem("lcx-probe-m3t"));
await probe.wait(() => probe.qa(".thread-row").length >= 2, { timeout: 10000, label: "both rows" });
const row = (goal) => probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith(goal));
probe.click(row("Alpha worktree"));
await probe.wait(() => probe.tabs().some((tab) => tab.selected && tab.title.startsWith("Alpha")), { label: "A in front" });
const runtime = await probe.api.GetSessionRuntime(window.__m3t.a);
window.__m3t.runtime = runtime;
return {
  runtime,
  mode: probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode,
  native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }],
  pass: runtime.kind === "worktree" && runtime.path !== __PROJECT__,
};

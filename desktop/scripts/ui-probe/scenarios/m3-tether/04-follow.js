// @screenshot tether-follow-1440
// @timeout 20000
// Following: the command center's checkout segment names A's branch with the link glyph, and the Explorer's
// heading names it too; the tree is read from A's worktree through Core, without the worktree's `.git`
// pointer file (Core lists it; the Explorer hides it at the root). Then a real ⌃` opens the terminal.
const { a, runtime } = window.__m3t;
const segment = () => probe.q(".command-center-checkout");
await probe.wait(() => probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode === "ide", { timeout: 5000, label: "IDE in front" });
await probe.wait(() => (segment()?.getAttribute("aria-label") || "").includes(runtime.branch), { timeout: 10000, label: "segment on A's branch" });
await probe.wait(() => probe.qa('[role="treeitem"]').length > 0, { timeout: 10000, label: "explorer rows" });
await probe.settle();
const label = segment().getAttribute("aria-label");
const head = probe.text(".ide-view-head");
const rows = probe.qa('[role="treeitem"] .ide-tree-name').map((el) => el.textContent);
const listedByCore = (await probe.api.SessionListDir(a, "")).entries.map((entry) => entry.name);
return {
  label, head, rows, listedByCore,
  glyph: Boolean(segment().querySelector(".command-center-mode")),
  native: [{ action: "key", key: "backtick", modifiers: ["ctrl"] }],
  pass: label === `IDE 当前操作的检出: ${runtime.branch}. 跟随会话：Alpha worktree` && head.includes(runtime.branch)
    // The daemon's directory listing already leaves .git out (DT-08); the explorer never shows it either way.
    && !rows.includes(".git") && rows.includes("README.md"),
};

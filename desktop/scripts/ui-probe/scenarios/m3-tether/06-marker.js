// @timeout 20000
// The typed command ran in A's worktree: the file is untracked there (Core's status of A) and not in the
// project checkout. The Explorer, refreshed, lists it. Then real input: a press on the Explorer's heading
// (nothing to act on; it only activates the inactive probe window) and a click on the checkout segment.
const api = probe.api;
const { a } = window.__m3t;
const typed = __NATIVE__;
const inA = await probe.wait(async () => (await api.SessionGitStatus(a)).files.some((file) => file.path === "tetherwt"), { timeout: 10000, label: "marker in A's worktree" }).catch(() => false);
const inProject = (await api.GitStatus()).files.some((file) => file.path === "tetherwt");
probe.click(probe.qa('.ide-view-head [aria-label="刷新"]')[0]);
const listed = await probe.wait(() => probe.qa('[role="treeitem"] .ide-tree-name').some((el) => el.textContent === "tetherwt"), { timeout: 5000, label: "explorer lists it" }).catch(() => false);
const box = probe.rect(".command-center-checkout");
const heading = probe.rect(".ide-view-head h2");
return {
  typed: typed.length, inA, inProject, listed,
  native: [
    { action: "click", x: Math.round(heading.x + 8), y: Math.round(heading.y + heading.height / 2) },
    { action: "click", x: Math.round(box.x + box.width / 2), y: Math.round(box.y + box.height / 2) },
  ],
  pass: inA === true && !inProject && listed === true,
};

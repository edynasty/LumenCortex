// @restart
// @timeout 30000
// The new shell ran in the project checkout. B is brought to the front in Agents: the pin holds. Back in the
// IDE the menu pins A's worktree; the app is then quit and started again.
const api = probe.api;
const { a, runtime } = window.__m3t;
const inProject = await probe.wait(async () => (await api.GitStatus()).files.some((file) => file.path === "tetherpj"), { timeout: 10000, label: "marker in the project" }).catch(() => false);
const inA = (await api.SessionGitStatus(a)).files.some((file) => file.path === "tetherpj");
const segment = () => probe.q(".command-center-checkout");
const radio = (mode) => probe.q(`.mode-switch [role="radio"][data-mode="${mode}"]`);

probe.click(radio("agents"));
await probe.wait(() => radio("agents").getAttribute("aria-checked") === "true", { label: "Agents in front" });
const row = (goal) => probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith(goal));
probe.click(row("Bravo checkout"));
await probe.wait(() => probe.tabs().some((tab) => tab.selected && tab.title.startsWith("Bravo")), { label: "B in front" });
probe.click(radio("ide"));
await probe.wait(() => radio("ide").getAttribute("aria-checked") === "true", { label: "IDE in front" });
const held = segment().getAttribute("aria-label");

probe.click(segment());
await probe.wait(() => probe.qa('[role="menu"] [role="menuitemradio"]').some((el) => el.textContent.startsWith(runtime.branch)), { timeout: 5000, label: "A's worktree offered" });
probe.click(probe.qa('[role="menu"] [role="menuitemradio"]').find((el) => el.textContent.startsWith(runtime.branch)));
await probe.wait(() => (segment()?.getAttribute("aria-label") || "") === `IDE 当前操作的检出: ${runtime.branch}. 已固定`, { timeout: 5000, label: "pinned on A" });
await probe.wait(() => probe.qa('[role="treeitem"] .ide-tree-name').some((el) => el.textContent === "tetherwt"), { timeout: 5000, label: "A's tree" });
await probe.settle();
// The store saves 300 ms after the last change; the runner's quit is a SIGTERM, which leaves no pagehide
// to flush on (as m2-a4/05 and m3-panel/13). Read back what is stored before quitting.
await probe.sleep(700);
const stored = probe.ls("lcx-workbench:").map((key) => JSON.parse(localStorage.getItem(key) || "null")?.ide).filter(Boolean);
const saved = stored.map((ide) => ({ tether: ide.tether, checkout: ide.checkout }));
return {
  inProject, inA, held, pinnedA: segment().getAttribute("aria-label"), saved,
  pass: inProject === true && !inA && held === "IDE 当前操作的检出: 项目检出. 已固定"
    && saved.some((ide) => ide.tether.pinned === a && ide.checkout.key === runtime.path),
};

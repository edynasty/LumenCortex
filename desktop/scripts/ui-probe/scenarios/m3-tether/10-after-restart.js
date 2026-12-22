// @screenshot tether-after-restart-1440
// @timeout 30000
// After the restart the IDE is in front, pinned on A's worktree (its tree read again from Core). Following
// again goes to the session brought forward last, B, in the project checkout.
const { a, b } = JSON.parse(localStorage.getItem("lcx-probe-m3t"));
const runtime = await probe.api.GetSessionRuntime(a);
const segment = () => probe.q(".command-center-checkout");
await probe.wait(() => probe.exists(".command-center-checkout"), { timeout: 20000, label: "IDE in front" });
await probe.resize(1440, 900);
await probe.wait(() => (segment()?.getAttribute("aria-label") || "") === `IDE 当前操作的检出: ${runtime.branch}. 已固定`, { timeout: 10000, label: "pin restored" });
await probe.wait(() => probe.qa('[role="treeitem"] .ide-tree-name').some((el) => el.textContent === "tetherwt"), { timeout: 10000, label: "A's tree" });
await probe.settle();
const restored = segment().getAttribute("aria-label");
probe.click(segment());
await probe.wait(() => probe.exists('[role="menu"] [role="menuitemcheckbox"]'), { timeout: 5000, label: "menu" });
probe.click(probe.q('[role="menu"] [role="menuitemcheckbox"]'));
await probe.wait(() => (segment()?.getAttribute("aria-label") || "").endsWith("跟随会话：Bravo checkout"), { timeout: 8000, label: "following B" });
await probe.wait(() => !probe.qa('[role="treeitem"] .ide-tree-name').some((el) => el.textContent === "tetherwt"), { timeout: 5000, label: "project tree" });
await probe.settle();
const following = segment().getAttribute("aria-label");
return {
  restored, following, b,
  pass: following === "IDE 当前操作的检出: 项目检出. 跟随会话：Bravo checkout",
};

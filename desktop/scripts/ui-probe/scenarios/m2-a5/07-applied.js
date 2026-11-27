// @screenshot delivery-applied
// @timeout 20000
// The real click made Core cherry-pick the worktree commit into the project checkout (its newest commit is
// now "Deliver probe change"). The checklist re-read Core: nothing left to apply is "not applicable", not
// "met" and not "verified", with no Apply button left beside it; the Apply result is written on that row
// as a status.
const [activate, click] = __NATIVE__;
const { w, l } = window.__m2a5;
const api = probe.api;
const item = (label) => probe.qa(".delivery-row").find((el) => el.querySelector(".delivery-label")?.textContent === label);
try {
  await probe.wait(async () => (await api.WorktreeHandoffPlan(w)).commits.length === 0, { timeout: 8000, label: "applied in Core" });
} catch (error) {
  return { activate, click, alert: probe.text('.delivery-note[role="alert"]'), pass: false };
}
const head = await api.RunShell(l, "git log -1 --format=%s | grep -qx 'Deliver probe change' && test -z \"$(git status --porcelain)\"");
await probe.wait(() => item("可以应用到主工作区")?.classList.contains("is-na"), { timeout: 8000, label: "checklist re-read" });
await probe.settle();
const handoff = item("可以应用到主工作区");
return {
  activate, click,
  headExit: head.exitCode,
  counts: probe.text(".delivery-counts"),
  handoff: handoff.querySelector(".delivery-text").textContent,
  note: probe.text('.delivery-note[role="status"]'),
  dialogGone: !probe.exists('.modal.dialog[data-state="open"]'),
  applyButton: Boolean(handoff.querySelector(".btn")),
  verifiedWord: /已验证|Verified/i.test(probe.q(".delivery").textContent),
  pass: head.exitCode === 0 && handoff.querySelector(".delivery-text").textContent === "没有待应用的提交"
    && probe.text('.delivery-note[role="status"]').startsWith("已应用")
    && item("没有冲突")?.classList.contains("is-met") && !handoff.querySelector(".btn")
    && !/已验证|Verified/i.test(probe.q(".delivery").textContent),
};

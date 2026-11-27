// @screenshot delivery-confirm
// The real click opened the confirmation; Core has applied nothing yet (the worktree commit is still
// unapplied). Then real input: an activating press on the dialog's title and a click on its Apply.
const [activate, click] = __NATIVE__;
const dialog = () => probe.q('.modal.dialog[role="dialog"]');
try {
  await probe.wait(() => dialog()?.dataset.state === "open" || (dialog() && !dialog().dataset.state?.includes("clos")), { timeout: 5000, label: "confirmation open" });
} catch (error) {
  return { activate, click, pass: false };
}
await probe.settle();
const { w } = window.__m2a5;
const plan = await probe.api.WorktreeHandoffPlan(w);
const confirm = [...dialog().querySelectorAll(".dialog-actions .btn")].find((el) => el.textContent.trim() === "应用到主工作区");
const title = dialog().querySelector(".dialog-title").getBoundingClientRect();
const box = confirm.getBoundingClientRect();
return {
  activate, click,
  title: dialog().querySelector(".dialog-title").textContent,
  unapplied: plan.commits.length,
  native: [
    { action: "click", x: Math.round(title.left + 8), y: Math.round(title.top + title.height / 2) },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: dialog().querySelector(".dialog-title").textContent === "应用这些提交？" && plan.commits.length === 1 && Boolean(confirm),
};

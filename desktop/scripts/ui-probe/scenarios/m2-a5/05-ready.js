// @screenshot delivery-ready
// @timeout 20000
// The real click re-read Core: committed, no conflicts and Apply all met ("1 commit can be applied to
// main"), Apply enabled; the file list below re-read too (no files changed), so the two agree. Then real
// input: an activating press on the title and a click on Apply.
const [activate, click] = __NATIVE__;
const item = (label) => probe.qa(".delivery-row").find((el) => el.querySelector(".delivery-label")?.textContent === label);
try {
  await probe.wait(() => item("可以应用到主工作区")?.classList.contains("is-met") && item("没有冲突")?.classList.contains("is-met") && probe.exists(".changes-empty"), { timeout: 8000, label: "re-read after refresh" });
} catch (error) {
  return { activate, click, handoff: item("可以应用到主工作区")?.textContent, files: probe.qa(".file-list .file-row").map((el) => el.textContent), pass: false };
}
await probe.settle();
const apply = probe.qa(".delivery-row .btn").find((el) => el.textContent.trim() === "应用到主工作区");
const title = probe.q(".delivery-head h2").getBoundingClientRect();
const box = apply.getBoundingClientRect();
const cx = Math.round(box.left + box.width / 2);
const cy = Math.round(box.top + box.height / 2);
return {
  activate, click,
  counts: probe.text(".delivery-counts"),
  handoff: item("可以应用到主工作区").querySelector(".delivery-text").textContent,
  applyDisabled: apply.disabled,
  filesEmpty: probe.exists(".changes-empty"),
  native: [
    { action: "click", x: Math.round(title.left + 8), y: Math.round(title.top + title.height / 2) },
    { action: "click", x: cx, y: cy },
  ],
  pass: item("可以应用到主工作区").querySelector(".delivery-text").textContent === "1 个提交可以应用到 main"
    && item("修改都已提交")?.classList.contains("is-met") && probe.exists(".changes-empty")
    && !apply.disabled && document.elementFromPoint(cx, cy)?.closest(".btn") === apply,
};

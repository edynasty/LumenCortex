// @screenshot delivery-blocked
// @timeout 30000
// W opened from the sidebar, its Changes view in front. The checklist, read from Core: committed not met
// (src/app.ts uncommitted in the worktree); no conflicts not met (src/app.ts also uncommitted in the
// project checkout, "本地" named as the other side); Apply not met because the worktree is dirty (the
// first reason a person would fix), Apply disabled, the commit listed by its 7-character prefix; no
// required checks and never run both "not applicable"; no "verified" anywhere.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
window.__m2a5 = JSON.parse(localStorage.getItem("lcx-probe-m2a5"));
await probe.wait(() => probe.qa(".thread-row").length >= 2, { timeout: 10000, label: "both rows" });
const row = probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith("Deliver the probe change"));
probe.click(row);
await probe.wait(() => probe.tabs().some((tab) => tab.selected && tab.title.startsWith("Deliver")), { label: "W in front" });
const changes = () => probe.qa('[role="radio"]').find((el) => (el.getAttribute("aria-label") || el.textContent.trim()) === "变更");
await probe.wait(() => changes(), { timeout: 5000, label: "Changes radio" });
probe.click(changes());
await probe.wait(() => probe.exists(".delivery") && probe.qa(".delivery-row.is-loading").length === 0, { timeout: 10000, label: "checklist read" });
await probe.settle();

const items = probe.qa(".delivery-row").map((el) => ({
  label: el.querySelector(".delivery-label")?.textContent,
  conclusion: [...el.classList].find((c) => c.startsWith("is-")),
  text: el.querySelector(".delivery-text")?.textContent,
  source: el.querySelector(".delivery-source")?.textContent,
  details: [...el.querySelectorAll(".delivery-details li")].map((li) => li.textContent),
}));
const by = Object.fromEntries(items.map((item) => [item.label, item]));
const apply = probe.qa(".delivery-row .btn").find((el) => el.textContent.trim() === "应用到主工作区");
return {
  ids: window.__m2a5,
  counts: probe.text(".delivery-counts"),
  items,
  files: probe.qa(".file-list .file-row").map((el) => el.textContent),
  applyDisabled: apply?.disabled ?? null,
  verifiedWord: /已验证|Verified/i.test(probe.q(".delivery").textContent),
  pass: by["修改都已提交"]?.conclusion === "is-unmet" && by["修改都已提交"].text === "1 个文件未提交"
    && by["没有冲突"]?.conclusion === "is-unmet" && by["没有冲突"].details.some((d) => d.includes("src/app.ts") && d.includes("本地"))
    && by["可以应用到主工作区"]?.conclusion === "is-unmet" && by["可以应用到主工作区"].text.startsWith("Worktree 还有未提交更改")
    && by["可以应用到主工作区"].details.length === 1 && /^[0-9a-f]{7}$/.test(by["可以应用到主工作区"].details[0])
    && by["必需的检查都满足"]?.conclusion === "is-na"
    && by["没有剩余义务"]?.conclusion === "is-na" && by["没有剩余义务"].text === "还没有运行"
    && apply?.disabled === true
    && !/已验证|Verified/i.test(probe.q(".delivery").textContent),
};

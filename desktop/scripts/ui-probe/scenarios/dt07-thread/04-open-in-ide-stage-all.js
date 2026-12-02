// @screenshot ide-scm-stage-all
// @timeout 30000
// DT-07 Batch 2 over the real Core. CP-F09: "在 IDE 中打开" on the diff head brings the IDE forward with
// src/app.ts open. SCM bulk: the IDE's Source Control
// "全部暂存" stages every change through Core's per-file stage, and Core's status says so afterwards.
const visible = (el) => el.getClientRects().length > 0 && !el.closest("[hidden], [inert], [aria-hidden='true']");
probe.click(probe.qa(".diff-file-open").filter(visible)[0]);
await probe.wait(() => probe.qa('.ide-tabs-list [role="tab"]').some((tab) => tab.textContent.trim().startsWith("app.ts")), { timeout: 10000, label: "app.ts open in the IDE" });
const ideRadio = probe.qa('[role="radiogroup"] [role="radio"]').find((radio) => radio.getAttribute("aria-checked") === "true")?.textContent.trim() ?? "";
await probe.wait(() => probe.qa(".rail-btn").filter(visible).some((btn) => (btn.getAttribute("aria-label") ?? "").startsWith("源代码管理")), { label: "IDE Source Control item" });
probe.click(probe.qa(".rail-btn").filter(visible).find((btn) => (btn.getAttribute("aria-label") ?? "").startsWith("源代码管理")));
await probe.wait(() => probe.qa('.ide-scm-all[aria-label="全部暂存"]').filter(visible).length === 1, { timeout: 10000, label: "Stage All Changes" });
const rowsBefore = probe.qa(".ide-scm-row [title]").map((el) => el.getAttribute("title"));
probe.click(probe.qa('.ide-scm-all[aria-label="全部暂存"]').filter(visible)[0]);
const staged = await probe.wait(async () => {
  const status = await probe.api.GitStatus();
  const files = status.files ?? [];
  return files.length >= 2 && files.every((file) => file.index !== " " && file.index !== "?") ? files : null;
}, { timeout: 10000, label: "Core reports every change staged" });
await probe.wait(() => probe.qa('.ide-scm-all[aria-label="全部取消暂存"]').filter(visible).length === 1, { timeout: 5000, label: "Unstage All Changes" });
await probe.settle();
const result = {
  ideRadio,
  rowsBefore,
  staged: staged.map((file) => `${file.index}${file.worktree} ${file.path}`),
};
result.pass = ideRadio.startsWith("IDE")
  && rowsBefore.includes("src/app.ts") && rowsBefore.includes("scratch.txt") && staged.some((f) => f.path === "scratch.txt" && f.index === "A");
if (!result.pass) throw new Error(`CP-F09 / SCM bulk check failed: ${JSON.stringify(result)}`);
return result;

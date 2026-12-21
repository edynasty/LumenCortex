// @screenshot first-project-restored
// @timeout 60000
// AC-P-02, LIFE-01 (DT-08): back in the first project its tabs are restored without a dialog, and the run
// started before the switch was not stopped by it: it is still running, or it completed on its own in the
// daemon. The step lets it finish so the restart in step 19 starts from a quiet project.
const { tabsFirst, first } = window.__probeSwitch;
const sameDir = (a, b) => a.replace(/^\/private/, "") === b.replace(/^\/private/, "");
const dialog = () => probe.qa('.dialog[role="dialog"]').find((el) => el.getAttribute("data-state") !== "closed");
probe.click(".project-button");
const item = await probe.wait(() => probe.qa(".project-menu-item").find((el) => el.querySelector(".project-menu-name")?.textContent.trim() === first.split("/").pop()), { label: "first project in the menu" });
probe.click(item);
await probe.sleep(300);
const asked = Boolean(dialog());
await probe.wait(async () => sameDir((await probe.api.GetState()).workspace, first), { timeout: 20000, label: "first project open" });
await probe.wait(() => probe.tabs().length === tabsFirst.length, { timeout: 10000, label: "tabs restored" });
await probe.settle();
const tabs = probe.tabs();
const state = await probe.api.GetState();
const run = state.sessions.find((s) => s.goal.startsWith("[slow] probe run during switch"));
const statusOnReturn = run?.status;
const activeRunsOnReturn = state.activeRuns.length;
await probe.wait(async () => !(await probe.api.GetState()).activeRuns.some((r) => r.sessionId === run?.id), { timeout: 40000, label: "run finished on its own" });
const finished = run ? (await probe.api.GetSession(run.id)).status : undefined;
const stripTitle = (t) => t.split(",")[0];
return {
  asked, restored: tabs.map((t) => t.title), expected: tabsFirst, statusOnReturn, activeRunsOnReturn, finished,
  pass: !asked && tabs.length === tabsFirst.length && tabs.every((t, i) => stripTitle(t.title) === stripTitle(tabsFirst[i]))
    && Boolean(run) && ["running", "completed"].includes(statusOnReturn) && finished === "completed",
};

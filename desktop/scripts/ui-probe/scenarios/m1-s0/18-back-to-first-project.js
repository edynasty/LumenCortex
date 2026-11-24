// @screenshot first-project-restored
// @timeout 40000
// AC-P-02: back in the first project its tabs are restored; the interrupted run is not silently resumed.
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
const interrupted = state.sessions.find((s) => s.goal.startsWith("[slow] probe run during switch"));
const stripTitle = (t) => t.split(",")[0];
return {
  asked, restored: tabs.map((t) => t.title), expected: tabsFirst, interruptedStatus: interrupted?.status, activeRuns: state.activeRuns.length,
  pass: !asked && tabs.length === tabsFirst.length && tabs.every((t, i) => stripTitle(t.title) === stripTitle(tabsFirst[i]))
    && state.activeRuns.length === 0 && interrupted && interrupted.status !== "completed",
};

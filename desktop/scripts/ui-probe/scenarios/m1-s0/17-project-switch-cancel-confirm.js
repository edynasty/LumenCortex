// @screenshot second-project
// @timeout 60000
// AC-A-14, AC-P-02: Cancel keeps the project and the run; confirming switches, and each project has its own tabs.
const { sessionId } = window.__probeSwitch;
const dialog = () => probe.qa('.dialog[role="dialog"]').find((el) => el.getAttribute("data-state") !== "closed");
const other = __PROJECT2__;
const first = __PROJECT__;
const sameDir = (a, b) => a.replace(/^\/private/, "") === b.replace(/^\/private/, "");
probe.click(dialog().querySelectorAll(".btn")[0]);
await probe.wait(() => !dialog(), { label: "dialog closed" });
const afterCancel = await probe.api.GetState();
const cancelKept = sameDir(afterCancel.workspace, first) && afterCancel.activeRuns.some((r) => r.sessionId === sessionId);
const tabsFirst = probe.tabs().map((t) => t.title);
probe.click(".project-button");
const item = await probe.wait(() => probe.qa(".project-menu-item").find((el) => el.querySelector(".project-menu-name")?.textContent.trim() === other.split("/").pop()), { label: "second project" });
probe.click(item);
await probe.wait(dialog, { label: "confirmation again" });
probe.click(dialog().querySelector(".btn-primary") || dialog().querySelectorAll(".btn")[1]);
await probe.wait(async () => sameDir((await probe.api.GetState()).workspace, other), { timeout: 20000, label: "second project open" });
await probe.wait(() => probe.tabs().length === 1, { label: "the second project's own tabs" });
await probe.settle();
const tabsSecond = probe.tabs().map((t) => t.title);
window.__probeSwitch = { tabsFirst, first };
return { cancelKept, tabsFirst, tabsSecond, pass: cancelKept && tabsFirst.length >= 4 && tabsSecond.length === 1 };

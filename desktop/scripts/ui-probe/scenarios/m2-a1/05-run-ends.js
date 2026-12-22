// @screenshot sessions-board-run-ended
// @timeout 30000
// The slow run ends while the board is open: its card leaves Running for Ended on the app's own run
// events, with no ListSessions read. Then a real mouse click on the failed session's card, after one in
// the title row's drag zone: the probe window is not active, and a first click only activates it.
const { delta } = window.__m2.ids;
await probe.wait(async () => !(await probe.api.GetState()).activeRuns.some((r) => r.sessionId === delta), { timeout: 25000, label: "Delta finished" });
const card = (title) => probe.qa(".sessions-card").find((el) => el.querySelector(".sessions-card-title")?.textContent === title);
await probe.wait(() => card("[slow] Delta long run")?.closest(".sessions-col")?.classList.contains("is-completed"), { timeout: 5000, label: "Delta under Ended" });
await probe.settle();
const runningCount = probe.qa(".sessions-col.is-running .sessions-card").length;
const counts = Object.fromEntries(probe.qa(".sessions-folder").map((el) => [el.dataset.folder, Number(el.querySelector(".list-row-meta")?.textContent)]));
const target = card("[fail] Bravo provider error");
const box = target.getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  listReads: window.__m2.listReads, runningCount, counts,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: window.__m2.listReads === 0 && runningCount === 0 && counts.running === 0 && counts.completed === 2,
};

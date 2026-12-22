// @timeout 30000
// The slow run ends while the home page is open: its row turns from running to ended in place. Then a real
// mouse click on the failed session's row, after one in the title row's drag zone: the probe window is not
// active, and a first click only activates it.
const { delta } = window.__m2.ids;
await probe.wait(async () => !(await probe.api.GetState()).activeRuns.some((r) => r.sessionId === delta), { timeout: 25000, label: "Delta finished" });
const row = (title) => probe.qa(".home-rows .brief-row").find((el) => el.title === title);
await probe.wait(() => row("[slow] Delta long run") && !row("[slow] Delta long run").querySelector(".hint-running"), { timeout: 5000, label: "Delta's row ended" });
await probe.settle();
const status = row("[slow] Delta long run").querySelector(".brief-row-status").textContent;
const target = row("[fail] Bravo provider error").getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  status,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(target.left + target.width / 2), y: Math.round(target.top + target.height / 2) },
  ],
  pass: status.length > 0,
};

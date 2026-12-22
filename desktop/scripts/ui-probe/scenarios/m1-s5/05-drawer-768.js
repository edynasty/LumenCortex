// @shown
// @timeout 60000
// A 768 px window, the window wholly on screen: the sidebar is a drawer below 880 (AppShell
// SIDEBAR_DOCK_MIN). Its entrance (drawer-start + the scrim's fade, motion spec §3.1) and its exit on
// Escape (drawer-start-out, fade-out), three of each, measured and bounded as in step 03. Back to 1440.
const until = (fn, label) => probe.wait(fn, { timeout: 3000, interval: 4, label });
await probe.menu("mode-agents");
await probe.resize(768, 900);
await probe.settle();
const open = () => probe.exists(".drawer-start") && probe.q(".drawer-start").dataset.state !== "closed";
const runs = {};
const measure = async (name, action) => { (runs[name] ??= []).push(await probe.frames(action)); };
for (let i = 0; i < 3; i += 1) {
  await measure("drawerOpen", async () => { await probe.menu("toggle-sidebar"); await until(open, "drawer open"); });
  await measure("drawerClose", () => { probe.key("Escape", probe.q(".drawer-start")); return until(() => !open(), "drawer closed"); });
}
await probe.resize(1440, 900);
const expect = { drawerOpen: ["drawer-start", "fade-in"], drawerClose: ["drawer-start-out", "fade-out"] };
const duration = { drawerOpen: 200, drawerClose: 120 };
const m = Object.fromEntries(Object.entries(runs).map(([name, list]) => [name, { ...probe.motion(list, duration[name]), animations: list.map((run) => run.animations) }]));
// AC-M-04, recorded as in step 03.
const budget = Object.entries(m).flatMap(([name, r]) => [
  ...(r.response > 100 ? [`${name}: response ${r.response} ms`] : []),
  ...(r.moving.p95 > 20 ? [`${name}: p95 while moving ${r.moving.p95} ms`] : []),
]);
const failures = Object.entries(m).flatMap(([name, r]) => [
  ...r.animations.flatMap((ran, i) => expect[name].filter((a) => !ran.includes(a)).map((a) => `${name} #${i + 1}: ${a} did not run`)),
]);
return { measurements: m, budget, failures, pass: failures.length === 0 };

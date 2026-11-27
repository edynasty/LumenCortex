// @shown
// @timeout 90000
// Diagnostic (not committed): IDE sidebar toggles with the terminal closed, then open; long frames per run.
const root = () => probe.q(".lc-window");
const until = (fn, label, timeout = 3000) => probe.wait(fn, { timeout, interval: 4, label });
await probe.menu("mode-ide");
await until(() => probe.qa('.mode-stack > [data-mode-view="ide"]').every((el) => !el.classList.contains("is-away")), "IDE");
const sidebar = (open) => async () => { await probe.menu("toggle-sidebar"); await until(() => root().classList.contains(open ? "has-sidebar" : "no-sidebar"), "sidebar"); };
const out = {};
const run = async (label) => {
  const list = [];
  for (let i = 0; i < 5; i += 1) {
    list.push(await probe.frames(sidebar(false), 400)); await probe.sleep(150);
    list.push(await probe.frames(sidebar(true), 400)); await probe.sleep(150);
  }
  const m = probe.motion(list, 200);
  out[label] = { moving: `${m.moving.frames}f p95 ${m.moving.p95} max ${m.moving.max} >20:${m.moving.over20}`, long: list.map((r) => r.long.filter((f) => f.at > r.applied && f.at < r.applied + 230).map((f) => `${f.at}:${f.gap}`).join(",")) };
};
if (probe.exists(".bottom-pane .xterm-screen") && !probe.q(".bottom-dock").hidden) await probe.menu("toggle-panel");
await probe.sleep(400);
await run("terminalClosed");
await probe.menu("toggle-panel");
await until(() => probe.rect(".bottom-pane .xterm-screen")?.width > 0, "terminal", 10000);
await probe.sleep(600);
await run("terminalOpen");
return out;

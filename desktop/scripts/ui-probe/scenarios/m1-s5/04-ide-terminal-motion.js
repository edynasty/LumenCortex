// @shown
// @timeout 90000
// The IDE at 1440 × 900 with the terminal open under the editors (LC-D14), the window wholly on screen.
// The sidebar and the Agent panel change the terminal's width as they move. The terminal refits as its
// box changes (no clipped columns, no late size; Owner rule, motion spec §5), but the shell must not
// hear about every frame: `ptyResizes` counts the sizes sent to it (TerminalResize through the bridge)
// and `gridChanges` the distinct widths of xterm's grid in each run. Frame intervals as in step 03,
// three runs of each, pooled and held to the same bounds.
const root = () => probe.q(".lc-window");
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length > 0 && views.every((el) => !el.classList.contains("is-away"));
};
const until = (fn, label, timeout = 3000) => probe.wait(fn, { timeout, interval: 4, label });
await probe.menu("mode-ide");
await until(() => front("ide"), "IDE in front");
if (!probe.exists(".bottom-pane .xterm-screen")) await probe.menu("toggle-panel");
await until(() => probe.rect(".bottom-pane .xterm-screen")?.width > 0, "terminal grid", 10000);
await probe.sleep(500);
await probe.settle();

const app = window.go.main.App;
const original = app.TerminalResize;
let sent = [];
app.TerminalResize = (...args) => { sent.push(args.slice(1).join("x")); return original(...args); };
const screen = probe.q(".bottom-pane .xterm-screen");
let widths = new Set();
const grid = new ResizeObserver(([entry]) => widths.add(Math.round(entry.contentRect.width)));
grid.observe(screen);
const runs = {};
const measure = async (name, action) => {
  sent = [];
  widths = new Set([Math.round(screen.getBoundingClientRect().width)]);
  const r = await probe.frames(action, 500);
  await probe.sleep(150);
  (runs[name] ??= []).push({ ...r, ptyResizes: sent.length, ptySizes: [...sent], gridChanges: widths.size - 1 });
};
const sidebar = (open) => async () => { await probe.menu("toggle-sidebar"); await until(() => root().classList.contains(open ? "has-sidebar" : "no-sidebar"), "sidebar"); };
const panelOpen = () => root().classList.contains("has-inspector");
const agentPanel = (open) => () => { probe.key("Alt+Meta+b", document.body); return until(() => panelOpen() === open, "Agent panel"); };
const railButtons = () => probe.qa('.lc-window [data-region="rail"] .rail-items .rail-btn');
const view = (index) => () => { probe.click(railButtons()[index]); return until(() => railButtons()[index].classList.contains("is-active"), `view ${index}`); };
const docked = panelOpen();
try {
  for (let i = 0; i < 3; i += 1) {
    await measure("sidebarClose", sidebar(false));
    await measure("sidebarOpen", sidebar(true));
    await measure(docked ? "agentPanelClose" : "agentPanelOpen", agentPanel(!docked));
    await measure(docked ? "agentPanelOpen" : "agentPanelClose", agentPanel(docked));
    await measure("viewSwitch", view(1));
    await measure("viewSwitch", view(0));
  }
} finally {
  app.TerminalResize = original;
  grid.disconnect();
}

const expect = {
  sidebarClose: ["--sidebar-current"], sidebarOpen: ["--sidebar-current"],
  agentPanelClose: ["--inspector-current"], agentPanelOpen: ["--inspector-current"], viewSwitch: ["fade-in"],
};
const duration = { sidebarClose: 200, sidebarOpen: 200, agentPanelClose: 200, agentPanelOpen: 200, viewSwitch: 120 };
const m = Object.fromEntries(Object.entries(runs).map(([name, list]) => [name, {
  ...probe.motion(list, duration[name]), animations: list.map((run) => run.animations),
  ptyResizes: list.map((run) => run.ptyResizes), ptySizes: list.map((run) => run.ptySizes), gridChanges: list.map((run) => run.gridChanges),
}]));
const moves = ["sidebarClose", "sidebarOpen", "agentPanelClose", "agentPanelOpen"];
// AC-M-04, recorded as in step 03.
const budget = Object.entries(m).flatMap(([name, r]) => [
  ...(r.response > 100 ? [`${name}: response ${r.response} ms`] : []),
  ...(r.moving.p95 > 20 ? [`${name}: p95 while moving ${r.moving.p95} ms`] : []),
]);
const failures = Object.entries(m).flatMap(([name, r]) => [
  ...r.animations.flatMap((ran, i) => expect[name].filter((a) => !ran.includes(a)).map((a) => `${name} #${i + 1}: ${a} did not run`)),
  // The shell hears of the new width (at least once) and not of every frame (at most three times in a
  // transition of about twelve frames); a view switch does not change the terminal's box.
  ...r.ptyResizes.flatMap((count, i) => (moves.includes(name) ? count < 1 || count > 3 : count !== 0) ? [`${name} #${i + 1}: ${count} sizes sent to the shell`] : []),
]);
return { measurements: m, budget, failures, pass: failures.length === 0 };

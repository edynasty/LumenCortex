// @shown
// @timeout 90000
// Agents at 1440 × 900, the window wholly on screen: each transition of motion spec §3.1–3.3 measured
// from the frame before its command until 450 ms after (probe.frames), three times where it can be
// repeated, the intervals pooled (probe.pooled). Every run must show running, one frame in, what the
// spec says moves, so a transition that never started cannot pass. AC-M-04: 95th percentile ≤ 20 ms.
const root = () => probe.q(".lc-window");
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length > 0 && views.every((el) => !el.classList.contains("is-away"));
};
const until = (fn, label, timeout = 3000) => probe.wait(fn, { timeout, interval: 4, label });
const tab = (index) => probe.qa('.lc-window > .toolbar [role="tab"]')[index];
probe.click(tab(2));
await until(() => probe.tabs()[2]?.selected, "thread tab");
if (!root().classList.contains("has-inspector")) probe.key("Meta+i", document.body);
await until(() => root().classList.contains("has-inspector"), "the thread's inspector");
await probe.settle();

const runs = {};
const measure = async (name, action, ms) => { (runs[name] ??= []).push(await probe.frames(action, ms)); };
const sidebar = (open) => async () => { await probe.menu("toggle-sidebar"); await until(() => root().classList.contains(open ? "has-sidebar" : "no-sidebar"), "sidebar"); };
const inspector = (open) => () => { probe.key("Meta+i", document.body); return until(() => root().classList.contains("has-inspector") === open, "inspector"); };
const toIde = async () => { await probe.menu("mode-ide"); await until(() => front("ide"), "IDE in front"); };
const toAgents = async () => { await probe.menu("mode-agents"); await until(() => front("agents"), "Agents in front"); };
const select = (index) => () => { probe.click(tab(index)); return until(() => probe.tabs()[index]?.selected, `tab ${index}`); };
// A thread tab comes back with its messages fetched from Core again (useSessionRuntimeState), a few
// frames after the tab is selected. The switch counts as applied once they are drawn, so the sample one
// frame later sees any entrance they replay (S5-IR-O01: sampled at the selection, it saw no messages).
const drawn = () => probe.qa(".msg-user, .msg-assistant").some((el) => el.getClientRects().length > 0 && !el.closest(".is-away, [hidden]"));
const selectThread = (index) => async () => { await select(index)(); await until(drawn, `tab ${index} messages drawn`); };

// The first switch to the IDE also mounts it (ModeStack: the IDE side is null until it first comes to
// the front), so it is measured on its own before any other; the switches after it are the ones a
// person repeats.
await measure("modeIdeFirst", toIde, 600);
await measure("modeAgents", toAgents, 600);
for (let i = 0; i < 3; i += 1) {
  await measure("sidebarClose", sidebar(false));
  await measure("sidebarOpen", sidebar(true));
  await measure("inspectorClose", inspector(false));
  await measure("inspectorOpen", inspector(true));
  // Tabs 1 and 2 are threads already drawn: going back to one replays nothing (§3.3, §6).
  await measure("tabSwitch", selectThread(i % 2 === 0 ? 1 : 2));
  await measure("modeIde", toIde, 600);
  await measure("modeAgents", toAgents, 600);
}
// A switch replays nothing in the workspace it leaves: one frame in, no animation runs inside a layer
// that is away (InspectorFrame keeps its two views in place; before S5 the column behind replayed its
// entrance, hidden, on every switch).
const behind = [];
for (const go of [toIde, toAgents]) {
  await go();
  await new Promise((resolve) => requestAnimationFrame(resolve));
  behind.push(...document.getAnimations().filter((a) => a.effect?.target?.closest?.(".is-away"))
    .map((a) => `${a.animationName || a.transitionProperty} @ ${a.effect.target.className}`));
  await probe.sleep(300);
}
// ⌘T in Agents goes to the permanent New thread tab, already rendered: it comes back unanimated. A task
// sent from it becomes a new tab, which fades in, and its first messages rise in (§3.3); that
// measurement covers the Core call and the start of the run's events.
for (const [i, title] of ["Charlie motion check", "Delta motion check", "Echo motion check"].entries()) {
  await measure("newTask", async () => { await probe.menu("new-tab"); await until(() => probe.tabs()[0]?.selected, "New thread tab"); });
  probe.type(".new-thread textarea", title);
  await until(() => !probe.q(".new-thread .send-btn").disabled, "send enabled");
  await measure("newTab", () => { probe.click(".new-thread .send-btn"); return until(() => probe.tabs().length === 4 + i, "new tab"); });
  await probe.wait(async () => (await probe.api.GetState()).activeRuns.length === 0, { timeout: 20000, label: `${title} finished` });
}

// What runs (motion spec §3.1 width via the registered properties at --dur-panel, §3.2 mode: content
// fade + thumb slide at --dur-base, §3.3 a new tab's fade and its first messages' rise), for how long,
// and what must not run: going back to a tab already drawn replays no message entrance (§3.3, §6).
const expect = {
  sidebarClose: ["--sidebar-current"], sidebarOpen: ["--sidebar-current"],
  inspectorClose: ["--inspector-current"], inspectorOpen: ["--inspector-current"],
  tabSwitch: [], newTask: [], newTab: ["fade-in"],
  modeIdeFirst: ["fade-in", "transform"], modeIde: ["fade-in", "transform"], modeAgents: ["fade-in", "transform"],
};
const duration = {
  sidebarClose: 200, sidebarOpen: 200, inspectorClose: 200, inspectorOpen: 200,
  tabSwitch: 0, newTask: 0, newTab: 160, modeIdeFirst: 160, modeIde: 160, modeAgents: 160,
};
const absent = { tabSwitch: ["rise-in"], newTask: ["rise-in"] };
const m = Object.fromEntries(Object.entries(runs).map(([name, list]) => [name, { ...probe.motion(list, duration[name]), animations: list.map((run) => run.animations) }]));
// AC-M-04 is recorded, not gating (frame times depend on the machine; ACCEPTANCE.md carries the
// verdict): the frame that draws the change ends within 100 ms of the command (RAIL's response budget),
// and while the transition runs the 95th percentile of the intervals is at most 20 ms.
const budget = Object.entries(m).flatMap(([name, r]) => [
  ...(r.response > 100 ? [`${name}: response ${r.response} ms`] : []),
  ...(r.moving.p95 > 20 ? [`${name}: p95 while moving ${r.moving.p95} ms`] : []),
]);
const failures = [
  ...Object.entries(m).flatMap(([name, r]) => [
    ...r.animations.flatMap((ran, i) => expect[name].filter((a) => !ran.includes(a)).map((a) => `${name} #${i + 1}: ${a} did not run`)),
    ...r.animations.flatMap((ran, i) => (absent[name] ?? []).filter((a) => ran.includes(a)).map((a) => `${name} #${i + 1}: ${a} ran`)),
  ]),
  ...behind.map((a) => `behind a mode switch: ${a}`),
];
return { measurements: m, behind, budget, failures, pass: failures.length === 0 };

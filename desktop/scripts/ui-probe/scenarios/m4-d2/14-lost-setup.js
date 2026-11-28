// @timeout 60000
// AC-D-09's terminate checked: the terminated program's pid is gone (a zombie not yet reaped counts as
// gone); the detached one's state is recorded. AC-D-10 set up: the breakpoints removed, a third launch
// runs freely (the program sleeps), "Running" once Core carried out its configure although Core itself
// still says "configuring" (M4-L14: lldb-dap sends no `continued` then); the runner then ends that
// session's lldb-dap with SIGKILL, from outside the app.
const d = window.__d2;
const [terminated, detached] = __HOST__;
const gone = (p) => !p.alive || p.command === "" || /defunct|<exiting>/.test(p.command);
const removeAll = () => d.buttonIn(d.section("Breakpoints"), (t) => t === "Remove All Breakpoints");
await probe.wait(removeAll, { timeout: 5000, label: "Remove All Breakpoints" });
probe.click(removeAll());
await probe.wait(() => probe.qa(".rd-view .rd-bp").length === 0 && d.marks().breakpoints.length === 0, { timeout: 5000, label: "breakpoints removed" });
const launchOpen = () => probe.exists(".rd-view .rd-launch");
if (!launchOpen()) probe.click(d.section("Launch").querySelector(".rd-section-toggle"));
await probe.wait(launchOpen, { timeout: 5000, label: "launch form" });
const start = () => probe.q('.rd-view .rd-launch button[type="submit"]');
await probe.wait(() => !start().disabled, { label: "Start enabled" });
probe.click(start());
await probe.wait(() => d.status() === "Running", { timeout: 20000, label: "running" });
const session = await probe.wait(async () => (await d.debugState()).sessions.find((s) => (s.state === "running" || s.state === "configuring") && s.adapterPid), { timeout: 5000, label: "live session" });
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ ...JSON.parse(localStorage.getItem("lcx-probe-m4d2")), lost: session.id }));
return {
  terminated, detached, status: d.status(), session: { id: session.id, coreState: session.state, adapterPid: session.adapterPid },
  host: [{ action: "kill", pid: session.adapterPid, signal: "SIGKILL" }],
  pass: gone(terminated) && d.status() === "Running",
};

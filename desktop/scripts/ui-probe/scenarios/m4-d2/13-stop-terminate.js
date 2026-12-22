// @timeout 60000
// AC-D-09, terminate. The second session (step 12) is paused at the breakpoint; Stop, "Terminate
// Program": Core's cleanup says terminated, and the runner checks that program's pid is gone (and
// records the program detached in step 11).
const d = window.__d2;
// The runner found the programs running build/app after step 12: the second launch's, and the detached
// one if it survived.
const [found] = __HOST__;
const { second, detached: firstPid } = JSON.parse(localStorage.getItem("lcx-probe-m4d2"));
const secondPid = found.pids.find((p) => p.pid !== firstPid)?.pid ?? null;
const detached = found.pids.find((p) => p.pid === firstPid) ?? null;
const session = (await d.debugState()).sessions.find((s) => s.id === second);
probe.click(".rd-view .rd-controls .rd-stop");
const dialog = () => probe.q('.modal-layer[data-state="open"] [role="dialog"]');
await probe.wait(() => dialog(), { timeout: 5000, label: "stop dialog" });
await probe.settle();
probe.click([...dialog().querySelectorAll("button")].find((b) => b.textContent.trim().startsWith("Terminate Program")));
await probe.wait(async () => { const s = (await d.debugState()).sessions.find((x) => x.id === second); return !s || s.state === "closed" || s.state === "terminated"; }, { timeout: 15000, label: "session ended" });
const notice = await probe.wait(() => probe.text(".rd-view .rd-callout.is-info span"), { timeout: 5000, label: "cleanup notice" });
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ ...JSON.parse(localStorage.getItem("lcx-probe-m4d2")), terminated: secondPid }));
return {
  found, secondPid, detachedSurvived: Boolean(detached), notice,
  host: [{ action: "alive", pid: secondPid }, { action: "alive", pid: firstPid }],
  pass: found.pids.length === (detached ? 2 : 1) && Number.isInteger(secondPid) && session.state === "stopped" && notice === "The program was terminated.",
};

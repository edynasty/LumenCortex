// @timeout 30000
// AC-D-06. The real F11 stepped into add(): "Paused · step", the top frame add at main.c:6 with main
// under it, the arrow on line 6, a 0 and b 1. Then a real F10 steps over line 6. The launched program
// (the runner found it after step 04: one process running build/app, under the app) is recorded.
const d = window.__d2;
const [found, adapter] = __HOST__;
const program = found.pids.length === 1 && found.pids[0].underApp ? found.pids[0] : null;
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ ...JSON.parse(localStorage.getItem("lcx-probe-m4d2")), firstPid: program?.pid ?? null }));
const stop = await d.stopped("step", "add", "main.c:6", "F11");
return {
  found, adapter, stop, native: [{ action: "key", key: "f10", modifiers: ["fn"] }],
  pass: Boolean(program) && adapter.alive === true && stop.marks.top[0] === 6 && stop.frames[1]?.name.includes("main") && stop.vars.a === "0" && stop.vars.b === "1",
};

// @timeout 30000
// AC-D-06. The real F5 continued to the breakpoint's next hit: "Paused · breakpoint" at main.c:13 with
// total 1 and i 2. Then a real ⇧⌘Y opens the Debug Console (it reaches the app, not macOS's Services
// shortcut, if the console comes up).
const d = window.__d2;
await probe.wait(() => d.vars().i === "2", { timeout: 20000, label: "second iteration" });
const stop = await d.stopped("breakpoint", "main", "main.c:13", "F5");
return {
  stop, native: [{ action: "key", key: "y", modifiers: ["cmd", "shift"] }],
  pass: stop.marks.top[0] === 13 && stop.vars.total === "1" && stop.vars.i === "2",
};

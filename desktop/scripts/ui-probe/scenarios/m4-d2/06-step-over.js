// @timeout 30000
// AC-D-06. The real F10 stepped over line 6: still in add(), now at main.c:7, sum 1. Then a real ⇧F11
// steps out.
const d = window.__d2;
const stop = await d.stopped("step", "add", "main.c:7", "F10");
return {
  stop, native: [{ action: "key", key: "f11", modifiers: ["fn", "shift"] }],
  pass: stop.marks.top[0] === 7 && stop.vars.sum === "1",
};

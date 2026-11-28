// @timeout 30000
// AC-D-06. The real ⇧F11 stepped out of add(): back in main at main.c:13 (the assignment of its result
// still to come), add gone from the stack. Then a real F5 continues.
const d = window.__d2;
const stop = await d.stopped("step", "main", "main.c:13", "⇧F11");
return {
  stop, native: [{ action: "key", key: "f5", modifiers: ["fn"] }],
  pass: stop.marks.top[0] === 13 && !stop.frames.some((f) => f.name.includes("add")),
};

// @screenshot d2-paused-1440
// @timeout 60000
// The real click set a breakpoint on line 13 (its glyph in the margin, the row "main.c:13" under
// Breakpoints). AC-D-05: build/app launched with "30" (it sleeps 30 s after its loop) stops there:
// "Paused · breakpoint", the call stack's top frame main at main.c:13, the editor's arrow and shaded line
// on line 13, and the locals with their values (total 0, i 1). Then a real F11 (with fn, as a keyboard
// sends it) steps into add().
const api = probe.api;
const d = window.__d2;
const clicked = d.marks();
probe.click(probe.qa(".rail .rail-btn").find((b) => b.getAttribute("aria-label")?.startsWith("Run and Debug")));
await probe.wait(() => probe.exists(".rd-view .rd-launch"), { timeout: 10000, label: "launch form" });
const listed = await probe.wait(() => probe.qa(".rd-view .rd-bp").map((row) => row.textContent.trim()).filter(Boolean), { timeout: 5000, label: "breakpoint listed" });
const [program, args] = probe.qa(".rd-view .rd-launch .rd-input");
probe.type(program, "build/app");
probe.type(args, "30");
const start = () => probe.q('.rd-view .rd-launch button[type="submit"]');
await probe.wait(() => !start().disabled, { label: "Start enabled" });
probe.click(start());
const stop = await d.stopped("breakpoint", "main", "main.c:13", "launch");
const session = (await d.debugState()).sessions.find((s) => s.state === "stopped");
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ ...JSON.parse(localStorage.getItem("lcx-probe-m4d2")), first: session.id }));
// A session you launched has no Agent run to hand it back to (M4-L16).
const handBack = Boolean(d.buttonIn(probe.q(".rd-view .rd-controls"), (t) => t === "Hand Back to Agent"));
return {
  clicked, listed, stop, owner: d.owner(), handBack,
  session: { id: session.id, state: session.state, owner: session.owner, targetPid: session.targetPid, adapterPid: session.adapterPid, stopReason: session.stopReason },
  host: [{ action: "find", program: `${__PROJECT__}/build/app` }, { action: "alive", pid: session.adapterPid }],
  native: [{ action: "key", key: "f11", modifiers: ["fn"] }],
  pass: clicked.breakpoints.some((b) => b.line === 13) && listed.some((t) => t.includes("main.c:13"))
    && stop.marks.top[0] === 13 && stop.marks.shaded === 1 && stop.vars.total === "0" && stop.vars.i === "1"
    && d.owner() === "Controlled by you" && !handBack && Boolean(stop.tab?.includes("main.c")),
};

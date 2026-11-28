// @screenshot d2-console-code-1440
// @timeout 60000
// AC-D-07, granted, in a session started after the grant. Whether the program detached in step 11 still
// runs is recorded (DEBUG-DETACH-001). A second launch stops at the breakpoint again
// (total 0, i 1); "Run code" can now be turned on, and "i * 10 + total" runs in the program and answers
// 10. The paused frame is read again after code ran (its locals still total 0, i 1).
const d = window.__d2;
const [detached] = __HOST__;
const launchOpen = () => probe.exists(".rd-view .rd-launch");
if (!launchOpen()) probe.click(d.section("Launch").querySelector(".rd-section-toggle"));
await probe.wait(launchOpen, { timeout: 5000, label: "launch form" });
const start = () => probe.q('.rd-view .rd-launch button[type="submit"]');
const [program, args] = probe.qa(".rd-view .rd-launch .rd-input");
const remembered = { program: program.value, args: args.value };
if (program.value !== "build/app") probe.type(program, "build/app");
if (args.value !== "30") probe.type(args, "30");
await probe.wait(() => !start().disabled, { label: "Start enabled" });
probe.click(start());
const stop = await d.stopped("breakpoint", "main", "main.c:13", "second launch");
const session = (await d.debugState()).sessions.find((s) => s.state === "stopped");
localStorage.setItem("lcx-probe-m4d2", JSON.stringify({ ...JSON.parse(localStorage.getItem("lcx-probe-m4d2")), second: session.id, detached: detached.pid }));

const code = () => probe.q(".bottom-dock .dc-code input");
await probe.wait(() => code() && !code().disabled, { timeout: 5000, label: "Run code enabled" });
const noteGone = !probe.exists(".bottom-dock .dc-grant-note");
probe.click(code());
await probe.wait(() => code().checked, { label: "Run code on" });
const input = probe.q(".bottom-dock .dc-input");
const lines = () => probe.qa(".bottom-dock .dc-line").map((li) => ({ kind: [...li.classList].find((c) => c.startsWith("is-"))?.slice(3), code: li.classList.contains("is-code"), text: li.querySelector(".dc-text")?.textContent ?? "" }));
const before = lines().length;
probe.type(input, "i * 10 + total");
probe.key("Enter", input);
await probe.wait(() => lines().slice(before).some((l) => l.kind === "value" || l.kind === "error" || l.kind === "refused"), { timeout: 10000, label: "answer" });
await probe.settle();
const answer = lines().slice(before);
return {
  detached, remembered, stop: { status: stop.status, top: stop.marks.top }, noteGone, answer, vars: d.vars(), status: d.status(),
  host: [{ action: "find", program: `${__PROJECT__}/build/app` }],
  pass: noteGone
    && answer.some((l) => l.kind === "input" && l.code) && answer.some((l) => l.kind === "value" && l.text.trim() === "10")
    && d.vars().total === "0" && d.vars().i === "1" && d.status() === "Paused · breakpoint",
};

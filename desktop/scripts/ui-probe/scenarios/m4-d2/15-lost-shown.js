// @screenshot d2-lost-1440
// @timeout 30000
// AC-D-10. The runner killed lldb-dap (only a process the app started). The session says "Debug session
// disconnected" with Core's reason (Core closes and unlists such a session at once; the row is the one
// Desktop keeps, DESIGN §3.8) and its state word is not "Running"; the Debug Console records the loss.
const d = window.__d2;
const [kill] = __HOST__;
await probe.wait(() => probe.text(".rd-view .rd-callout.is-error strong") === "Debug session disconnected", { timeout: 20000, label: "disconnected callout" });
await probe.settle();
const id = JSON.parse(localStorage.getItem("lcx-probe-m4d2")).lost;
const session = (await d.debugState()).sessions.find((s) => s.id === id);
const consoleLines = probe.qa(".bottom-dock .dc-line.is-event .dc-text").map((t) => t.textContent);
return {
  kill, status: d.status(), callout: probe.text(".rd-view .rd-callout.is-error"), core: { state: session?.state, error: session?.error },
  consoleLast: consoleLines.slice(-3),
  pass: kill.ok === true && kill.command.includes("lldb-dap") && d.status() !== "Running" && !d.status().startsWith("Running")
    && probe.text(".rd-view .rd-callout.is-error").length > "Debug session disconnected".length && consoleLines.some((t) => t.startsWith("Debugger disconnected")),
};

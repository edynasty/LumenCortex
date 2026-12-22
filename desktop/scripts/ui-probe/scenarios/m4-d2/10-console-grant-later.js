// @screenshot d2-console-restart-1440
// @timeout 30000
// AC-D-07, granted while a session runs (M4-L12). Under Permissions, "Allow evaluation with side effects
// and conditional breakpoints" turned on (a widening: no confirmation) reaches Core's grant. Core fixes
// a debug session's permissions when it starts, so the paused session keeps evaluating read-only:
// Permissions says a permission turned on applies to sessions started afterwards, and "Run code" stays
// off with "Restart needed" (the next launch, step 12, runs code).
const d = window.__d2;
const permissions = await d.openSection("Permissions");
const evaluateBox = [...permissions.querySelectorAll(".rd-check")].find((l) => l.textContent.startsWith("Allow evaluation"))?.querySelector("input");
probe.click(evaluateBox);
await probe.wait(async () => (await d.debugState()).grant.allowEvaluate === true, { timeout: 10000, label: "Core grant allows evaluation" });
const code = () => probe.q(".bottom-dock .dc-code input");
await probe.wait(() => probe.text(".bottom-dock .dc-grant-note") === "Restart needed", { timeout: 5000, label: "restart note" });
const hint = probe.text(".rd-view .rd-permissions .rd-hint");
const toggle = { disabled: code().disabled, checked: code().checked, title: code().closest("label").title, note: probe.text(".bottom-dock .dc-grant-note") };
const grant = (await d.debugState()).grant;
return {
  grant, hint, toggle, status: d.status(),
  pass: grant.allowEvaluate === true && toggle.disabled && !toggle.checked && toggle.note === "Restart needed"
    && toggle.title.startsWith("This debug session started before") && hint.startsWith("A permission turned on applies to debug sessions started afterwards")
    && d.status() === "Paused · breakpoint",
};

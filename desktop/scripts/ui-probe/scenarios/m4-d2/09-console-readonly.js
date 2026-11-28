// @screenshot d2-console-readonly-1440
// @timeout 30000
// AC-D-07, "Run code" off. The real ⇧⌘Y opened the IDE panel on the Debug Console with the keyboard in
// its input. "total" is looked up in the paused frame and answers 1; "total + 1" is refused with the
// read-only rule (not "debugging failed"); "Run code" cannot be turned on and says it needs the grant.
// The session's events are in the record (started, paused).
const d = window.__d2;
const dock = () => probe.q(".bottom-dock");
await probe.wait(() => dock()?.querySelector('[role="tab"][aria-selected="true"]')?.textContent.trim() === "Debug Console", { timeout: 5000, label: "Debug Console in front" });
const input = () => probe.q(".bottom-dock .dc-input");
await probe.wait(() => document.activeElement === input(), { timeout: 3000, label: "console input focused" });
const lines = () => probe.qa(".bottom-dock .dc-line").map((li) => ({ kind: [...li.classList].find((c) => c.startsWith("is-"))?.slice(3), text: li.querySelector(".dc-text")?.textContent ?? "" }));
const evaluate = async (expression, expect) => {
  const before = lines().length;
  probe.type(input(), expression);
  probe.key("Enter", input());
  await probe.wait(() => lines().length >= before + 2 && lines().slice(before).some((l) => l.kind === expect), { timeout: 10000, label: `answer to ${expression}` });
  return lines().slice(before);
};
const name = await evaluate("total", "value");
const expression = await evaluate("total + 1", "refused");
const code = probe.q(".bottom-dock .dc-code input");
await probe.settle();
return {
  name, expression, events: lines().filter((l) => l.kind === "event").map((l) => l.text),
  runCode: { disabled: code?.disabled, note: probe.text(".bottom-dock .dc-grant-note") },
  pass: name.some((l) => l.kind === "value" && l.text.trim() === "1")
    && expression.some((l) => l.kind === "refused" && l.text.startsWith("Without “Run code”"))
    && !expression.some((l) => l.kind === "error")
    && code?.disabled === true && probe.text(".bottom-dock .dc-grant-note") === "Needs grant",
};

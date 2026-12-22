// @screenshot panel-restart-dark-1440
// @timeout 30000
// After the restart the IDE is in front with the panel's tabs as they were, the conversation is read again
// from Core with the whole reply, and the draft is gone (drafts live in memory only). Nothing the user
// typed or the model wrote is in storage.
const expect = JSON.parse(localStorage.getItem("lcx-probe-expect-m3") || "null");
await probe.wait(() => probe.exists(".inspector-slot .agent-panel"), { timeout: 15000, label: "panel" });
await probe.wait(() => probe.q(".agent-panel .agent-panel-body")?.textContent.includes("part 39"), { timeout: 15000, label: "the whole reply, read from Core" });
await probe.settle();
const got = {
  mode: probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode,
  tabs: probe.qa('.agent-panel [role="tab"]').map((el) => ({ title: el.textContent.trim(), active: el.getAttribute("aria-selected") === "true" })),
};
const draft = probe.q(".agent-panel textarea")?.value;
const stored = probe.ls("lcx-workbench:").map((key) => localStorage.getItem(key)).join("\n");
const leaks = ["part 39", "probe reply", "M3 panel draft"].filter((needle) => stored.includes(needle));
return {
  expect, got, draft, leaks, storedChars: stored.length,
  pass: JSON.stringify(got) === JSON.stringify(expect) && draft === "" && leaks.length === 0,
};

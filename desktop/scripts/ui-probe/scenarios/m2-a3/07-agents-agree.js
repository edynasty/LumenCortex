// @screenshot agents-after
// Escape closes the inbox and, the badge being gone, gives the focus to the switch. Back in Agents, the
// All Sessions board (still the Agents tab in front, from step 03) has moved the card from "Needs you" to
// Ended; the sidebar has no "Needs you" group and the home page no "Needs you" section: one source.
probe.key("Escape", document.activeElement);
await probe.wait(() => !probe.exists(".pulse-inbox"), { timeout: 3000, label: "inbox closed" });
await probe.wait(() => document.activeElement?.matches('.mode-switch [role="radio"][aria-checked="true"]'), { timeout: 3000, label: "focus on the switch" });
probe.click('.mode-switch [role="radio"][data-mode="agents"]');
await probe.wait(() => probe.q('.mode-switch [role="radio"][data-mode="agents"]')?.getAttribute("aria-checked") === "true", { label: "Agents in front" });
await probe.wait(() => probe.q(".sessions-card")?.closest(".sessions-col")?.classList.contains("is-completed"), { timeout: 5000, label: "card under Ended" });
const card = probe.q(".sessions-card");
const board = { column: [...card.closest(".sessions-col").classList].find((c) => c.startsWith("is-")), phase: card.dataset.phase };
probe.click(probe.qa('.lc-window > .toolbar [role="tab"]')[0]);
await probe.wait(() => probe.exists(".new-thread textarea"), { timeout: 5000, label: "home" });
await probe.settle();
return {
  board,
  sidebarAttention: probe.qa(".thread-group.group-attention .thread-row-title").length,
  homeNeedsYou: probe.exists("#home-needs-you"),
  pass: board.column === "is-completed" && probe.qa(".thread-group.group-attention .thread-row-title").length === 0 && !probe.exists("#home-needs-you"),
};

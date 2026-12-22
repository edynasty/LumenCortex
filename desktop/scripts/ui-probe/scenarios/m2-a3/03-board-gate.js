// @screenshot board-gate
// AC-A-05's gate case: All Sessions as a board, the gated session's card in "Needs you" with the gate
// phase (Core's waiting_gate). Step 07 finds the same card under Ended once the approval has run it.
probe.click('.rail .rail-btn[data-page="sessions"]');
await probe.wait(() => probe.exists(".sessions-page"), { timeout: 5000, label: "All Sessions" });
const layout = probe.qa('.sessions-page .page-bar-actions [role="radio"]');
probe.click(layout[1]);
await probe.wait(() => probe.qa(".sessions-card").length === 1, { timeout: 5000, label: "one card" });
await probe.settle();
const card = probe.q(".sessions-card");
const column = [...card.closest(".sessions-col").classList].find((c) => c.startsWith("is-"));
return {
  column, phase: card.dataset.phase, title: card.querySelector(".sessions-card-title")?.textContent,
  pass: column === "is-attention" && card.dataset.phase === "gate",
};

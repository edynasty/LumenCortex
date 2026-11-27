// @screenshot sessions-list-1440
// The list, read from Core's ListSessions and merged with the live state: four rows, each in the phase
// its Core status says (the running one by this process's own run), the folders counting the same, and
// the "Needs you" folder agreeing with the rail's attention badge, which the sidebar's own grouping feeds.
const ids = window.__m2.ids;
await probe.wait(() => probe.qa(".sessions-row").length === 4, { timeout: 10000, label: "four rows" });
await probe.settle();
const row = (title) => probe.qa(".sessions-row").find((el) => el.querySelector(".sessions-title")?.textContent === title);
const phases = {
  alpha: row("Alpha turn ends")?.dataset.phase,
  bravo: row("[fail] Bravo provider error")?.dataset.phase,
  created: row("Charlie not started")?.dataset.phase,
  delta: row("[slow] Delta long run")?.dataset.phase,
};
const counts = Object.fromEntries(probe.qa(".sessions-folder").map((el) => [el.dataset.folder, Number(el.querySelector(".list-row-meta")?.textContent)]));
const railLabel = probe.q('.rail .rail-btn[data-page="threads"]').getAttribute("aria-label");
const railCount = Number(/\((\d+)\)$/.exec(railLabel)?.[1] ?? 0);
const bravoSituation = row("[fail] Bravo provider error")?.querySelector(".sessions-situation")?.textContent ?? "";
// The data columns: the selection column (A2-1b, DESIGN §3.8) is always there and is not one of them.
const visibleHead = probe.qa(".sessions-head > :not(.sessions-cell-check)").filter((el) => getComputedStyle(el).display !== "none").length;
const tab = probe.q('.lc-window > .toolbar [role="tab"][aria-selected="true"]')?.textContent.trim();
return {
  ids, phases, counts, railLabel, bravoSituation, visibleHead, tab,
  summary: probe.q(".sessions-summary")?.textContent,
  pass: phases.alpha === "completed" && phases.bravo === "failed" && phases.created === "created" && phases.delta === "running"
    && counts.all === 4 && counts.attention === 1 && counts.running === 1 && counts.created === 1 && counts.completed === 1 && counts.archived === 0
    && railCount === counts.attention && bravoSituation.length > 0 && visibleHead === 6,
};

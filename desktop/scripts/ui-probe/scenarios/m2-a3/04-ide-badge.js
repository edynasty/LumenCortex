// @screenshot ide-badge
// In the IDE the Agents segment's badge counts the gated session (one, approval). The badge's own button
// sits after the radio group, covers the drawn badge, and is closed. Then a real click on the title row's
// drag zone (the probe window is not active; a first click only activates it) and one on the badge.
probe.click('.mode-switch [role="radio"][data-mode="ide"]');
await probe.wait(() => probe.q('.mode-switch [role="radio"][data-mode="ide"]')?.getAttribute("aria-checked") === "true", { label: "IDE in front" });
await probe.wait(() => probe.exists(".mode-pulse-hit"), { timeout: 5000, label: "badge button" });
await probe.settle();
const pill = probe.q(".mode-pulse").getBoundingClientRect();
const hit = probe.q(".mode-pulse-hit");
const box = hit.getBoundingClientRect();
const cx = Math.round(pill.left + pill.width / 2);
const cy = Math.round(pill.top + pill.height / 2);
const covers = box.left <= pill.left && box.right >= pill.right && box.top <= pill.top && box.bottom >= pill.bottom;
const zone = probe.titleRow().drag;
return {
  count: probe.text(".mode-pulse"),
  label: hit.getAttribute("aria-label"),
  expanded: hit.getAttribute("aria-expanded"),
  inGroup: Boolean(hit.closest('[role="radiogroup"]')),
  covers, topAtCentre: document.elementFromPoint(cx, cy) === hit,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: cx, y: cy },
  ],
  pass: probe.text(".mode-pulse") === "1" && probe.q(".mode-pulse").classList.contains("is-approval") && hit.getAttribute("aria-expanded") === "false"
    && !hit.closest('[role="radiogroup"]') && covers && document.elementFromPoint(cx, cy) === hit,
};

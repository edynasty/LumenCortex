// @screenshot sessions-batch-selected
// The press on Echo two's box selected it and focused the box (WebKit focuses a checkbox on a click when
// it has an explicit tabindex, as the rows' boxes do), so the real ⌘A reached the page: the batch bar
// replaced the page bar with all five selected, and the Edit menu's Select All did not also run (no text
// selection in the document). The running session is still running. Then a real press on Pin, which has
// no tabindex: where WebKit leaves the focus is the next step's question.
const [activate, press, key] = __NATIVE__;
const focus = document.activeElement?.className ?? "";
await probe.wait(() => probe.exists(".sessions-batch"), { timeout: 3000, label: "the batch bar" });
await probe.settle();
const rows = probe.qa(".sessions-row-wrap");
const checked = rows.filter((el) => el.querySelector(".sessions-row-check input")?.checked).length;
const selectedTint = rows.filter((el) => el.classList.contains("is-selected")).length;
const count = probe.q(".sessions-batch-count")?.textContent.trim();
const textSelection = String(getSelection());
const stillRunning = (await probe.api.GetState()).activeRuns.some((r) => r.sessionId === window.__m2b.running);
const buttons = probe.qa(".sessions-batch .page-bar-actions .btn");
const actions = buttons.map((el) => el.textContent.trim());
const pin = buttons.find((el) => /^(Pin|固定)$/.test(el.textContent.trim()));
const box = pin.getBoundingClientRect();
const zone = probe.titleRow().drag;
const barHeight = Math.round(probe.q(".sessions-batch").getBoundingClientRect().height);
return {
  activate, press, key, focus, count, checked, selectedTint, textSelection, stillRunning, actions, barHeight,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(box.left + box.width / 2), y: Math.round(box.top + box.height / 2) },
  ],
  pass: checked === 5 && selectedTint === 5 && /5/.test(count) && textSelection === "" && stillRunning && barHeight === 36,
};

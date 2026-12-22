// The real Esc cleared the selection from the bar: the page bar is back, no box is checked, and the
// focus went to a row rather than staying on a bar that is gone. Then the same mouse user's way in
// again, with the window active: a press on Echo two's box and ⌘A.
const [key] = __NATIVE__;
await probe.wait(() => !probe.exists(".sessions-batch"), { timeout: 3000, label: "the bar gone" });
await probe.settle();
const checked = probe.qa(".sessions-row-check input").filter((el) => el.checked).length;
const focusedRow = document.activeElement?.classList.contains("sessions-row") ? document.activeElement.getAttribute("title") : null;
const check = probe.qa(".sessions-row-wrap").find((el) => el.querySelector(".sessions-row")?.getAttribute("title") === "Echo two")
  .querySelector(".sessions-row-check input").getBoundingClientRect();
const zone = probe.titleRow().drag;
return {
  key, checked, focusedRow,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(check.left + check.width / 2), y: Math.round(check.top + check.height / 2) },
    { action: "key", key: "a", modifiers: ["cmd"] },
  ],
  pass: checked === 0 && focusedRow !== null,
};

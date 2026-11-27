// @screenshot inbox-open
// The real click opened the inbox under the badge, still in the IDE: one row, naming the gate, with
// "Approve and continue". Core is not asked to approve anything yet. Then real input again: the runner
// gave activation back after step 03, and a press on an inactive window only activates it (WebKit never
// sees it), so first a press on the inbox's title (inside the list, nothing to act on, no light dismiss
// if it does arrive), then the click on the button.
const [activate, click] = __NATIVE__;
const inbox = () => probe.q('.pulse-inbox[role="dialog"]');
await probe.wait(() => inbox(), { timeout: 5000, label: "inbox open" });
await probe.settle();
const rows = probe.qa(".pulse-inbox .brief-item");
const button = rows[0]?.querySelector(".btn");
const badge = probe.q(".mode-pulse-hit").getBoundingClientRect();
const list = inbox().getBoundingClientRect();
const target = button.getBoundingClientRect();
const { id } = window.__m2a3;
// Every pointer, mouse, click and focus event the real click produces, for step 05's report.
window.__events = [];
const describe = (node) => node instanceof Element ? `${node.tagName.toLowerCase()}.${[...node.classList].join(".")}` : String(node?.nodeName ?? node);
for (const type of ["pointerdown", "mousedown", "pointerup", "mouseup", "click", "focusin", "focusout"]) {
  window.addEventListener(type, (event) => window.__events.push({ type, target: describe(event.target), detail: event.detail, button: event.button, prevented: event.defaultPrevented, t: Math.round(performance.now()) }), true);
  window.addEventListener(type, (event) => event.defaultPrevented && window.__events.push({ type: `${type}:prevented-by-handler`, target: describe(event.target) }), false);
}
return {
  activate, click,
  rows: rows.map((row) => row.querySelector(".brief-row").getAttribute("aria-label")),
  button: button?.getAttribute("aria-label"),
  expanded: probe.q(".mode-pulse-hit").getAttribute("aria-expanded"),
  ide: probe.q('.mode-switch [role="radio"][data-mode="ide"]').getAttribute("aria-checked"),
  below: Math.round(list.top - badge.bottom), inside: list.left >= 8 && list.right <= innerWidth - 8,
  status: (await probe.api.GetSession(id)).status,
  native: [
    { action: "click", x: Math.round(probe.q(".pulse-inbox-title").getBoundingClientRect().left + 10), y: Math.round(probe.q(".pulse-inbox-title").getBoundingClientRect().top + 8) },
    { action: "click", x: Math.round(target.left + target.width / 2), y: Math.round(target.top + target.height / 2) },
  ],
  pass: rows.length === 1 && rows[0].textContent.includes("Apply migration 0007_session_tags")
    && button?.getAttribute("aria-label") === "确认并继续：Apply migration 0007_session_tags"
    && probe.q(".mode-pulse-hit").getAttribute("aria-expanded") === "true"
    && probe.q('.mode-switch [role="radio"][data-mode="ide"]').getAttribute("aria-checked") === "true"
    && list.top > badge.bottom && list.left >= 8 && list.right <= innerWidth - 8,
};

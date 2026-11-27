// @screenshot inspector-320
// @timeout 20000
// The gated session in front with the Inspector on Run at its default width (320). Every tab's label is
// whole (no scrollWidth beyond clientWidth), the strip and the close button stay inside the header, and
// the permission picker's value ("Workspace") is whole while its description gives way.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
const row = () => probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith("Echo apply"));
await probe.wait(() => row(), { timeout: 10000, label: "sidebar row" });
probe.click(row());
await probe.wait(() => probe.tabs().some((tab) => tab.selected && tab.title.startsWith("Echo apply")), { label: "session in front" });
if (!document.querySelector(".lc-window").classList.contains("has-inspector")) probe.key("Meta+i", document.body);
await probe.wait(() => probe.exists(".inspector-head"), { timeout: 5000, label: "inspector" });
probe.click(probe.qa('.inspector-head [role="radio"]').find((el) => el.textContent.trim() === "Run"));
await probe.wait(() => probe.exists(".inspector .tp-select"), { timeout: 5000, label: "Run pane" });
await probe.settle();

window.__m2a6Measure = () => {
  const inspector = document.querySelector(".inspector").getBoundingClientRect();
  const head = document.querySelector(".inspector-head");
  const close = head.querySelector(":scope > .icon-btn").getBoundingClientRect();
  const tabs = [...head.querySelectorAll('[role="radio"]')].map((tab) => ({ label: tab.textContent, width: Math.round(tab.getBoundingClientRect().width), clipped: tab.scrollWidth > tab.clientWidth }));
  const picker = [...document.querySelectorAll(".inspector .tp-select")].find((el) => el.getAttribute("aria-label") === "Permissions");
  const value = picker.querySelector(".desktop-select-trigger-copy > span");
  const description = picker.querySelector(".desktop-select-trigger-copy small");
  return {
    width: Math.round(inspector.width),
    tabs,
    headerScrolls: head.scrollWidth > head.clientWidth + 1,
    closeInside: close.right <= inspector.right + 1,
    value: { text: value.textContent, clipped: value.scrollWidth > value.clientWidth },
    description: { clipped: description ? description.scrollWidth > description.clientWidth : null },
    fonts: getComputedStyle(head.querySelector('[role="radio"]')).fontFamily,
  };
};
const m = window.__m2a6Measure();
return {
  ...m,
  pass: m.width === 320 && m.tabs.length === 5 && m.tabs.every((tab) => !tab.clipped) && !m.headerScrolls && m.closeInside
    && m.value.text === "Workspace" && !m.value.clipped,
};

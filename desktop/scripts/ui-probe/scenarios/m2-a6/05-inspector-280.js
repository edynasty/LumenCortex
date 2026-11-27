// @screenshot inspector-280
// The Inspector at its narrowest (280, Home on its resize handle): the tabs give up padding, not words; the
// picker's value stays whole. The pane width is restored afterwards (the layout is a window preference).
const handle = probe.qa('[role="separator"]').find((el) => /inspector/i.test(el.getAttribute("aria-label") || ""));
handle.focus();
probe.key("Home", handle);
await probe.wait(() => Math.round(document.querySelector(".inspector").getBoundingClientRect().width) === 280, { timeout: 5000, label: "280 wide" });
await probe.settle();
const m = window.__m2a6Measure();
probe.key("End", handle);
return {
  ...m,
  pass: m.width === 280 && m.tabs.length === 5 && m.tabs.every((tab) => !tab.clipped) && !m.headerScrolls && m.closeInside
    && m.value.text === "Workspace" && !m.value.clipped,
};

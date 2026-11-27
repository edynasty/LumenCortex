// The real click opened All Tabs over the running thread, the focus in its filter. Then two real ↓.
const [, click] = __NATIVE__;
await probe.wait(() => probe.exists(".all-tabs input"), { timeout: 3000, label: "All Tabs" });
await probe.settle();
const field = probe.q(".all-tabs input");
return {
  click: click.ok, focused: document.activeElement === field, rows: probe.qa('.all-tabs [role="option"]').length,
  native: [{ action: "key", key: "down" }, { action: "key", key: "down" }],
  pass: document.activeElement === field && probe.qa('.all-tabs [role="option"]').length >= 4,
};

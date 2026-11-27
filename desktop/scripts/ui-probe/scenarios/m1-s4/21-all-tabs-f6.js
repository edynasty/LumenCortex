// The real Escape closed the palette; the real click opened All Tabs with the focus in its filter. Then a
// real F6.
const [escape, , click] = __NATIVE__;
await probe.wait(() => !probe.exists(".palette"), { timeout: 3000, label: "palette closed" });
await probe.wait(() => probe.exists(".all-tabs input"), { timeout: 3000, label: "All Tabs" });
await probe.settle();
const field = probe.q(".all-tabs input");
return {
  escape: escape.ok, click: click.ok, focused: document.activeElement === field,
  native: [{ action: "key", key: "f6" }],
  pass: document.activeElement === field,
};

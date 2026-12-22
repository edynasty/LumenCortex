// The list opened again, its filter empty and focused. Then a real Escape.
const [, click] = __NATIVE__;
await probe.wait(() => probe.exists(".all-tabs input"), { timeout: 3000, label: "All Tabs again" });
await probe.settle();
const field = probe.q(".all-tabs input");
return {
  click: click.ok, value: field.value, focused: document.activeElement === field,
  native: [{ action: "key", key: "escape" }],
  pass: field.value === "" && document.activeElement === field,
};

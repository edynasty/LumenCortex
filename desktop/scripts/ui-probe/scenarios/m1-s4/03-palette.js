// @screenshot palette-query
// The real ⌘K opened the palette with the focus in its field: commands (nothing is recently used in a
// fresh home) and the prefix hints at the foot. A query is set in the field directly, as an input method
// active on this Mac would compose typed letters: Reset Layout is found by its Chinese name. Then a real
// Escape.
const [key] = __NATIVE__;
await probe.wait(() => probe.exists(".palette .palette-input input"), { timeout: 5000, label: "palette" });
await probe.settle();
const field = probe.q(".palette .palette-input input");
const title = field.getAttribute("aria-label");
const focused = document.activeElement === field;
const groups = probe.qa('.palette [role="group"]').map((el) => el.getAttribute("aria-label"));
const hints = probe.qa(".palette .palette-hints kbd").map((el) => el.textContent.trim());
probe.type(field, "布局");
await probe.wait(() => probe.qa('.palette [role="option"]').some((el) => /重置布局|Reset Layout/.test(el.textContent)), { label: "Reset Layout found" });
await probe.settle();
const found = probe.qa('.palette [role="option"]').map((el) => el.querySelector(".palette-label")?.textContent.trim());
return {
  key, title, focused, groups, hints, found,
  native: [{ action: "key", key: "escape" }],
  pass: /命令面板|Command palette/i.test(title || "") && focused && groups.length >= 1 && hints.includes("/") && hints.includes(">"),
};

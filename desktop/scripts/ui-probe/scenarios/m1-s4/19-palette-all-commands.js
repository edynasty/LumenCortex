// S4-IR-F02 in WebKit: a one-letter query lists every matching command, not the first eight. The query
// is set in the field directly (input methods, see 03). Then real ↓ presses, one fewer than the commands,
// which must take the cursor to the last command.
const [key] = __NATIVE__;
await probe.wait(() => probe.exists(".palette .palette-input input"), { timeout: 5000, label: "palette" });
await probe.settle();
const field = probe.q(".palette .palette-input input");
probe.type(field, "s");
await probe.wait(() => probe.qa('.palette [role="group"]').length > 0, { label: "results for s" });
await probe.settle();
const commands = probe.qa('.palette [role="group"]')[0].querySelectorAll('[role="option"]').length;
window.__s4.commands = commands;
return {
  key, commands, groups: probe.qa('.palette [role="group"]').map((el) => el.getAttribute("aria-label")),
  native: Array.from({ length: Math.max(0, commands - 1) }, () => ({ action: "key", key: "down" })),
  pass: document.activeElement === field && commands > 8,
};

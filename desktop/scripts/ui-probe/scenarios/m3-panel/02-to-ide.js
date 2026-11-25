// The project opens in Agents; a real ⌃⌘2 (View > IDE, the native menu's accelerator) brings the IDE forward.
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 15000, label: "tab strip" });
await probe.resize(1440, 900);
return {
  mode: probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode,
  native: [{ action: "key", key: "2", modifiers: ["ctrl", "cmd"] }],
};

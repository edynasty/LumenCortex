// The real ⌘W closed the Settings tab; the window stays, Agents in front. Then a real ⌘, (the File
// menu's Settings…) opens Settings again.
const [close] = __NATIVE__;
const settingsTab = () => probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
await probe.wait(() => !settingsTab(), { label: "settings tab closed" });
return {
  close, visibility: document.visibilityState,
  tabs: probe.qa('.lc-window > .toolbar [role="tab"]').map((el) => el.getAttribute("aria-label")),
  native: [{ action: "key", key: "comma", modifiers: ["cmd"] }],
  pass: document.visibilityState === "visible" && !settingsTab(),
};

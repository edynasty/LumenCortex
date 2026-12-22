// ⌘W closed the editor and the window stayed up. Then a real ⇧⌘T (File > Reopen Closed Tab), which in
// the IDE reopens the most recently closed editor.
const [key] = __NATIVE__;
await probe.wait(() => probe.qa('.ide-tabs-list [role="tab"]').length === 0, { timeout: 3000, label: "editor closed" });
return {
  key, visibility: document.visibilityState,
  native: [{ action: "key", key: "t", modifiers: ["cmd", "shift"] }],
  pass: document.visibilityState === "visible",
};

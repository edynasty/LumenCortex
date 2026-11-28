// @screenshot find
// @timeout 15000
// ⌘F opened VS Code's find widget in the editor, with the keyboard in it. Then real Escape and ⌘L.
await probe.wait(() => probe.exists(".code-view-host .find-widget.visible"), { timeout: 5000, label: "find widget" });
const inFind = Boolean(document.activeElement?.closest(".find-widget"));
return {
  inFind, nativeResults: __NATIVE__,
  native: [{ action: "key", key: "escape" }, { action: "key", key: "l", modifiers: ["cmd"] }],
  pass: inFind,
};

// The real Escape closed the palette and gave the focus back to the tab that had it. Then a real ⌘P
// (View > Go to File…).
const [escape] = __NATIVE__;
await probe.wait(() => !probe.exists(".palette"), { timeout: 3000, label: "palette closed" });
await probe.settle();
return {
  escape, focused: document.activeElement?.id || document.activeElement?.tagName, expected: window.__s4.returnTo,
  native: [{ action: "key", key: "p", modifiers: ["cmd"] }],
  pass: document.activeElement?.id === window.__s4.returnTo,
};

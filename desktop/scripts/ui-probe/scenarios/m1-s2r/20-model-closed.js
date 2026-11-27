// The real ⌘W closed the Settings tab with the provider form's draft in it: no confirmation, because
// nothing is lost (the draft outlives the tab). The OMP import sheet is always mounted, as a role="dialog"
// under a hidden layer (Modal keeps its unsaved input); only a dialog on screen counts as a confirmation.
// Then a real ⌘, opens Settings again.
const [close] = __NATIVE__;
const settingsTab = () => probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
await probe.wait(() => !settingsTab(), { label: "settings tab closed" });
await probe.settle();
const dialogs = probe.qa('[role="dialog"], [role="alertdialog"]').map((el) => ({
  className: el.className,
  label: el.getAttribute("aria-label"),
  shown: !el.closest("[hidden], [inert]") && el.getClientRects().length > 0,
}));
return {
  close, dialogs,
  native: [{ action: "key", key: "comma", modifiers: ["cmd"] }],
  pass: !settingsTab() && dialogs.every((d) => !d.shown),
};

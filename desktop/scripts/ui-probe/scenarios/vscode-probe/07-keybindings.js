// V5: VS Code default keybindings vs LC's keymap (registry comparison + synthetic dispatch to a
// focused editor). Synthetic DOM events only; no native input is sent.
// @timeout 30000
const report = await window.__lcProbe.keybindingReport();
return report;

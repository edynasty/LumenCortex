// Back to the dark token set; the same overrides are re-applied over the dark base theme.
// @screenshot vscode-probe-dark-parts
await window.__lcProbe.setTheme("dark");
await probe.settle();
const measured = await window.__lcProbe.measureHosts();
return { theme: document.documentElement.dataset.theme, measured };

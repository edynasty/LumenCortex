// V6: light theme generated from the LC tokens (base theme + LC colour overlay), then measured.
// @screenshot vscode-probe-light
await window.__lcProbe.setTheme("light");
await probe.settle();
const measured = await window.__lcProbe.measureHosts();
return { theme: document.documentElement.dataset.theme, measured };

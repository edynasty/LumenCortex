// @screenshot panel-terminal-dark-1440
// @timeout 20000
// ⌃` opened the terminal under the editors only (DESIGN_DECISIONS.md LC-D14): the panel keeps its height
// and its composer at the bottom, and the terminal ends where the editors end. Then a real ⌘L from the
// terminal, which has the keyboard. `shell` is what the login shell printed on start (xterm's DOM
// renderer): the probe's zsh reads its startup files from the isolated home (run.mjs, ZDOTDIR), so
// nothing of the owner's shell set-up shows here.
await probe.wait(() => { const dock = probe.q(".bottom-dock"); return dock && !dock.hidden; }, { label: "panel area open" });
await probe.wait(() => probe.exists(".bottom-dock .xterm"), { timeout: 10000, label: "terminal" });
await probe.wait(() => Boolean(document.activeElement?.closest(".xterm")), { timeout: 5000, label: "terminal has the keyboard" });
await probe.settle();
const panel = probe.rect(".agent-panel");
const dock = probe.rect(".bottom-dock");
const main = probe.rect(".main-pane");
const shell = (probe.text(".bottom-dock .xterm-rows") || "").replace(/\s+/g, " ").trim().slice(0, 400);
return {
  panel, dock, main, before: window.__m3.panel, shell,
  native: [{ action: "key", key: "l", modifiers: ["cmd"] }],
  pass: JSON.stringify(panel) === JSON.stringify(window.__m3.panel)
    && dock.x + dock.width <= panel.x && Math.abs(dock.x + dock.width - (main.x + main.width)) <= 1 && dock.y >= main.y + main.height,
};

// @screenshot terminal-open
// @timeout 30000
// AC-N-04: with the terminal focused only the listed keys are the app's; everything else is the shell's.
const dockOpen = () => { const el = probe.q(".bottom-dock"); return Boolean(el) && !el.hidden; };
const selected = () => probe.tabs().findIndex((t) => t.selected);
await probe.menu("toggle-panel");
await probe.wait(dockOpen, { timeout: 8000, label: "panel open" });
await probe.wait(() => probe.exists(".xterm textarea"), { timeout: 15000, label: "xterm" });
await probe.settle();
const helper = probe.q(".xterm textarea");
helper.focus();
const focusInTerminal = document.activeElement === helper || Boolean(document.activeElement?.closest?.(".xterm"));
const before = selected();
const cmd2 = probe.key("Meta+" + (before === 1 ? "3" : "2"), helper);
const back = probe.key("Meta+BracketLeft", helper);
await probe.sleep(200);
const afterKeys = selected();
const toggle = probe.key("Control+Backquote", helper);
await probe.wait(() => !dockOpen(), { label: "⌃` closes the panel from the terminal" });
return {
  focusInTerminal, cmd2, back, before, afterKeys, toggle,
  pass: focusInTerminal && cmd2 === false && back === false && afterKeys === before && toggle === true,
};

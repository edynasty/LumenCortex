// The round trip read nothing from Core for the conversation, kept the draft and the panel where it was,
// and gave the keyboard back to the panel's composer. Then a real ⌃` opens the terminal.
const front = (mode) => {
  const views = probe.qa(`.mode-stack > [data-mode-view="${mode}"]`);
  return views.length === 2 && views.every((el) => !el.classList.contains("is-away"));
};
await probe.wait(() => front("ide"), { timeout: 5000, label: "IDE in front" });
await probe.settle();
const reads = [...window.__m3.reads];
const composer = probe.q(".agent-panel textarea");
const panel = probe.rect(".agent-panel");
return {
  reads, draft: composer?.value, focus: document.activeElement === composer, panel, before: window.__m3.panel,
  native: [{ action: "key", key: "backtick", modifiers: ["ctrl"] }],
  pass: reads.length === 0 && composer?.value === "M3 panel draft" && document.activeElement === composer
    && JSON.stringify(panel) === JSON.stringify(window.__m3.panel),
};

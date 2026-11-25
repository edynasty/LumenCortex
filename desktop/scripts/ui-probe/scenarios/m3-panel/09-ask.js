// ⌘L from the terminal put the caret in the panel's composer (with the draft). Then a real ⌥⌘B, VS Code's
// "Toggle Secondary Side Bar", closes the panel.
const composer = probe.q(".agent-panel textarea");
return {
  focus: document.activeElement === composer, draft: composer?.value,
  native: [{ action: "key", key: "b", modifiers: ["alt", "cmd"] }],
  pass: document.activeElement === composer && composer.value === "M3 panel draft",
};

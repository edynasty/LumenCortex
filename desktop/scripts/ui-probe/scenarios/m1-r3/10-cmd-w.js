// The real ⌘W closed the active thread tab and the window is still shown.
const closed = await probe.wait(() => probe.tabs().length === window.__r3.count - 1, { timeout: 3000, label: "tab closed after ⌘W" })
  .then(() => true).catch(() => false);
const ids = probe.tabs().map((tab) => tab.id);
return {
  closed, tabs: probe.tabs(), visibility: document.visibilityState,
  pass: closed && !ids.includes(window.__r3.closing) && document.visibilityState === "visible",
};

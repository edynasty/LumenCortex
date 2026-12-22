// The panel came back on the same conversation, with the draft (drafts are kept per conversation). Then
// the window narrows below the panel's docking width (1024): the panel undocks, and a real ⌘L opens it
// as a drawer.
const visible = (selector) => {
  const el = probe.q(selector);
  if (!el) return false;
  const box = el.getBoundingClientRect();
  return box.width > 0 && box.height > 0 && getComputedStyle(el).visibility !== "hidden";
};
await probe.wait(() => visible(".inspector-slot .agent-panel"), { timeout: 5000, label: "panel open" });
await probe.settle();
const selected = probe.q('.agent-panel [role="tab"][aria-selected="true"]')?.textContent.trim();
const draft = probe.q(".agent-panel textarea")?.value;
await probe.resize(900, 900);
await probe.wait(() => !visible(".agent-panel"), { timeout: 5000, label: "panel undocked" });
await probe.settle();
return {
  selected, draft,
  native: [{ action: "key", key: "l", modifiers: ["cmd"] }],
  pass: Boolean(selected?.includes(window.__m3.text)) && draft === "M3 panel draft",
};

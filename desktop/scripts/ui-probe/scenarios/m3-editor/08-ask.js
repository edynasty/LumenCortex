// @timeout 15000
// ⌘L from the editor belongs to LC: the Agent panel's composer has the keyboard. Then a real click back
// into the editor and a real ⌘W.
await probe.wait(() => document.activeElement?.closest(".agent-panel") && document.activeElement.tagName === "TEXTAREA", { timeout: 5000, label: "panel composer focused" });
const first = probe.qa(".code-view-host .view-line").sort((a, b) => parseFloat(a.style.top) - parseFloat(b.style.top))[0];
const r = first.getBoundingClientRect();
window.__m3e.tabsBefore = probe.qa('[role="tablist"][aria-label] [role="tab"]').filter((el) => el.closest(".ide-group")).length;
const zone = probe.titleRow().drag;
return {
  composer: document.activeElement.getAttribute("aria-label"),
  editorTabs: window.__m3e.tabsBefore,
  native: [
    { action: "click", x: zone.x, y: zone.y },
    { action: "click", x: Math.round(r.left + 120), y: Math.round(r.top + r.height / 2) },
    { action: "key", key: "w", modifiers: ["cmd"] },
  ],
  pass: true,
};

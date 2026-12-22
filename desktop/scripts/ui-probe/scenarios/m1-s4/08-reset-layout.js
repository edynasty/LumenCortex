// @screenshot reset-layout
// The real drag widened the IDE sidebar. View > Reset Layout (no accelerator; the probe runs the menu
// item's command) puts it back to 264 and leaves util.ts open with the IDE in front. Then a real ⌃⌘1
// (View > Agents).
const [activate, drag] = __NATIVE__;
const width = () => Math.round(probe.q(".lc-window .sidebar-slot").getBoundingClientRect().width);
await probe.settle();
const dragged = width();
// The handle's pointer events from step 07's drag, compressed: the press, how many moves and their first and
// last x, the release (M2-L04).
const events = window.__s4.dragEvents ?? [];
const moves = events.filter(([type]) => type === "m");
const received = {
  sequence: events.filter(([type]) => type !== "m").map(([type, x, buttons]) => `${type}@${x}/${buttons}`),
  moves: moves.length, firstMoveX: moves[0]?.[1], lastMoveX: moves.at(-1)?.[1],
};
await probe.menu("reset-layout");
await probe.wait(() => width() === 264, { timeout: 3000, label: `sidebar back to 264 (now ${width()})` });
await probe.settle();
const editors = probe.qa('.ide-tabs-list [role="tab"]').map((el) => el.textContent.trim());
const mode = probe.q('.mode-switch [role="radio"][aria-checked="true"]')?.dataset.mode;
return {
  drag: { ok: drag.ok, moved: drag.moved, activeBefore: drag.activeBefore, activeAfter: drag.activeAfter },
  activated: activate?.activeAfter, received, before: window.__s4.sidebarBefore, dragged, reset: width(), editors, mode,
  native: [{ action: "key", key: "1", modifiers: ["ctrl", "cmd"] }],
  pass: dragged >= window.__s4.sidebarBefore + 60 && drag.moved?.dx === 0 && mode === "ide" && editors.some((title) => /util\.ts/.test(title)),
};

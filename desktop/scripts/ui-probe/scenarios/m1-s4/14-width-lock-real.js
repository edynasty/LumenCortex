// @screenshot width-lock-real
// The real click on the same point closed the tab under it. The activating click before it took the
// pointer to the drag zone, off the strip, which lifts the lock (DESIGN §8.6 release); if the page saw no
// leave, the lock still holds and the scroll position and the + must not have moved. Which of the two
// happened is reported; the close itself is required.
const [activate, click] = __NATIVE__;
const list = probe.q(".lc-window > .toolbar .tabstrip-list");
const { x, y, after: before } = window.__s4.lock;
await probe.wait(() => probe.qa('.lc-window > .toolbar [role="tab"]').length === before.tabs - 1, { timeout: 3000, label: "second close" });
await probe.settle();
const now = {
  tabs: probe.qa('.lc-window > .toolbar [role="tab"]').length,
  scrollLeft: Math.round(list.scrollLeft),
  plus: Math.round(probe.q(".lc-window > .toolbar .tabstrip-new, .lc-window > .toolbar .tabstrip > .icon-btn")?.getBoundingClientRect().left ?? -1),
  locked: list.classList.contains("is-width-locked"),
  under: document.elementFromPoint(x, y)?.closest('[role="tab"]')?.textContent.trim() ?? null,
};
const held = !now.locked || (now.scrollLeft === before.scrollLeft && now.plus === before.plus);
return {
  activate: activate.ok, click: click.ok, before, now, held,
  pass: now.tabs === before.tabs - 1 && held,
};

// @screenshot pin-a
// @timeout 30000
// A is opened from the sidebar with the inspector on Run; its subject strip names A, quietly (not pinned).
// Then real input: a press on the strip's title (nothing to act on; it only activates the inactive probe
// window) and a click on the pin.
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
await probe.resize(1440, 900);
window.__m2a4 = JSON.parse(localStorage.getItem("lcx-probe-m2a4"));
const a = { id: window.__m2a4.a };
await probe.wait(() => probe.qa(".thread-row").length >= 2, { timeout: 10000, label: "both rows" });

const row = (goal) => probe.qa(".thread-row").find((el) => (el.getAttribute("aria-label") || "").startsWith(goal));
probe.click(row("Alpha pinned worktree"));
await probe.wait(() => probe.tabs().some((tab) => tab.selected && tab.title.startsWith("Alpha")), { label: "A in front" });
if (!document.querySelector(".lc-window").classList.contains("has-inspector")) probe.key("Meta+i", document.body);
await probe.wait(() => probe.exists(".inspector .inspector-subject"), { timeout: 5000, label: "subject strip" });
probe.click(probe.qa('.inspector-head [role="radio"]').find((el) => el.textContent.trim() === "运行"));
await probe.wait(() => probe.exists(".inspector .shell-form"), { label: "Run pane" });
await probe.settle();

const strip = probe.q(".inspector-subject");
const pin = strip.querySelector(".icon-btn");
const title = strip.querySelector(".inspector-subject-title").getBoundingClientRect();
const box = pin.getBoundingClientRect();
const cx = Math.round(box.left + box.width / 2);
const cy = Math.round(box.top + box.height / 2);
return {
  ids: window.__m2a4,
  runtimeA: (await api.GetSessionRuntime(a.id)).kind,
  strip: strip.textContent,
  pressed: pin.getAttribute("aria-pressed"),
  topAtPin: document.elementFromPoint(cx, cy)?.closest(".icon-btn") === pin,
  native: [
    { action: "click", x: Math.round(title.left + 8), y: Math.round(title.top + title.height / 2) },
    { action: "click", x: cx, y: cy },
  ],
  pass: (await api.GetSessionRuntime(a.id)).kind === "worktree" && strip.textContent === "Alpha pinned worktree"
    && pin.getAttribute("aria-pressed") === "false" && !probe.exists(".inspector-subject-tag")
    && document.elementFromPoint(cx, cy)?.closest(".icon-btn") === pin,
};

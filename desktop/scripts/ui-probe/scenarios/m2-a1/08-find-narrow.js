// @screenshot sessions-list-700
// The real ⌘F put the focus in the search field. A query narrows the board to the one match; then, in a
// 700-wide window (sidebar a drawer, page about 640 wide), the list drops Agent and Model by WebKit's own
// container query and keeps Status, Session, Runs in and Last activity.
const [key] = __NATIVE__;
const field = probe.q(".sessions-search input");
const focused = document.activeElement === field;
probe.type(field, "bravo");
await probe.wait(() => probe.qa(".sessions-card").length === 1, { timeout: 3000, label: "one match" });
const match = probe.q(".sessions-card .sessions-card-title")?.textContent;
probe.type(field, "");
await probe.wait(() => probe.qa(".sessions-card").length === 4, { timeout: 3000, label: "all four again" });

await probe.resize(700, 760);
probe.click(probe.qa('.sessions-page .page-bar-actions [role="radio"]')[0]);
await probe.wait(() => probe.qa(".sessions-row").length === 4, { timeout: 3000, label: "the list" });
await probe.settle();
const head = probe.qa(".sessions-head > :not(.sessions-cell-check)").filter((el) => getComputedStyle(el).display !== "none").map((el) => el.className.match(/sessions-cell-(\w+)/)[1]);
const page = Math.round(probe.q(".sessions-page").getBoundingClientRect().width);
const overflow = document.documentElement.scrollWidth - innerWidth;
return {
  key, focused, match, head, page, overflow,
  pass: focused && match === "[fail] Bravo provider error" && head.join() === "status,title,runtime,time" && overflow === 0,
};

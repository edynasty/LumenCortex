// @timeout 20000
// Both checkouts are cleaned through Core: W's shell restores src/app.ts in the worktree, L's shell
// restores it in the project checkout and removes the fixture's untracked file. The checklist does not
// poll: it still shows what it last read. Then real input: a press on the checklist's title (nothing to
// act on; it only activates the inactive probe window) and a click on its refresh button.
const { w, l } = window.__m2a5;
const worktree = await probe.api.RunShell(w, "git checkout -- src/app.ts && test -z \"$(git status --porcelain)\"");
const checkout = await probe.api.RunShell(l, "git checkout -- src/app.ts && rm -f scratch.txt && test -z \"$(git status --porcelain)\"");
await probe.settle();
const title = probe.q(".delivery-head h2").getBoundingClientRect();
const refresh = probe.q(".delivery-head .icon-btn");
const box = refresh.getBoundingClientRect();
const cx = Math.round(box.left + box.width / 2);
const cy = Math.round(box.top + box.height / 2);
const stillBlocked = probe.qa(".delivery-row").find((el) => el.querySelector(".delivery-label")?.textContent === "可以应用到主工作区")?.classList.contains("is-unmet");
return {
  worktreeExit: worktree.exitCode,
  checkoutExit: checkout.exitCode,
  refreshLabel: refresh.getAttribute("aria-label"),
  stillBlocked,
  topAtRefresh: document.elementFromPoint(cx, cy)?.closest(".icon-btn") === refresh,
  native: [
    { action: "click", x: Math.round(title.left + 8), y: Math.round(title.top + title.height / 2) },
    { action: "click", x: cx, y: cy },
  ],
  pass: worktree.exitCode === 0 && checkout.exitCode === 0 && refresh.getAttribute("aria-label") === "刷新交付清单" && stillBlocked === true
    && document.elementFromPoint(cx, cy)?.closest(".icon-btn") === refresh,
};

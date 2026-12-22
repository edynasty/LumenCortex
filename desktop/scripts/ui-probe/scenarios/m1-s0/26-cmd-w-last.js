// @timeout 30000
// AC-T-05: with no closable tab left, close-tab hides the window and the app keeps running.
for (let i = 0; i < 12 && probe.tabs().length > 1; i++) {
  const last = probe.qa('.tabstrip [role="tab"]').pop();
  probe.rightClick(last);
  const items = await probe.wait(() => { const found = probe.qa('.is-fixed-menu [role="menuitem"]'); return found.length ? found : null; }, { label: "menu" });
  const unpin = items.find((el) => ["取消固定", "Unpin tab"].includes(el.textContent.trim()));
  if (unpin) {
    probe.click(unpin);
    await probe.wait(() => !probe.tabs().some((t) => t.pinned), { label: "unpinned" });
    continue;
  }
  probe.click(items.find((el) => ["关闭标签页", "Close tab"].includes(el.textContent.trim())));
  await probe.sleep(150);
}
const left = probe.tabs().length;
await probe.menu("close-tab");
const hidden = await probe.wait(() => document.visibilityState === "hidden", { timeout: 8000, label: "window hidden" }).then(() => true).catch(() => false);
const info = await probe.api.ProbeInfo();
const tabsAfter = probe.tabs().length;
return { left, hidden, alive: info.probe === true && info.pid > 0, tabsAfter, pass: left === 1 && hidden && info.pid > 0 && tabsAfter === 1 };

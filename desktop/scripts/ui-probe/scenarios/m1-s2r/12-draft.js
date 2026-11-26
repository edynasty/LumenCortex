// @screenshot draft-unsaved
// Back at 1440 wide, on General: an unsaved edit, "Agents running at once" to 9. The digit is set in the
// field directly (an input method active on this Mac would compose typed keys). Models and back: the
// General pane unmounts and mounts again, the edit stays (AC-G-03). The draft marks the General item,
// the Settings tab (its name says so) and the save bar (M1-L10). Then a real ⌘W closes the Settings tab.
await probe.resize(1440, 900);
const navItem = (name) => probe.qa(".settings-page .settings-nav-item").find((el) => name.test(el.textContent.trim()));
probe.click(navItem(/^(通用|General)$/));
const sel = '.settings-page [data-setting="general.concurrency"]';
await probe.wait(() => probe.exists(`${sel} .concurrency-input`), { label: "concurrency field" });
const saved = probe.q(`${sel} .concurrency-input`).value;
probe.type(probe.q(`${sel} .concurrency-input`), "9");
await probe.wait(() => probe.exists(`${sel} .draft-bar.is-dirty`), { label: "save bar marks the draft" });
probe.click(navItem(/^(模型与提供商|Models & providers)$/));
await probe.wait(() => !probe.exists(`${sel} .concurrency-input`), { label: "General unmounted" });
probe.click(navItem(/^(通用|General)$/));
await probe.wait(() => probe.exists(`${sel} .concurrency-input`), { label: "General mounted again" });
const field = probe.q(`${sel} .concurrency-input`);
await probe.settle();
const tab = probe.qa('.lc-window > .toolbar [role="tab"]').find((el) => /^(设置|Settings)(,|$)/.test(el.getAttribute("aria-label") || ""));
const marks = {
  nav: probe.qa(".settings-page .settings-nav-item").filter((el) => el.querySelector(".draft-mark")).map((el) => el.textContent.trim()),
  tabName: tab?.getAttribute("aria-label") ?? null,
  tabDot: Boolean(tab?.querySelector(".draft-mark")),
  bar: probe.text(`${sel} .draft-bar-status`),
};
window.__s2rSaved = saved;
return {
  saved, value: field.value, marks,
  native: [{ action: "key", key: "w", modifiers: ["cmd"] }],
  pass: saved !== "9" && field.value === "9" && marks.nav.length === 1 && /^(通用|General)$/.test(marks.nav[0])
    && /(未保存的修改|Unsaved changes)/.test(marks.tabName || "") && marks.tabDot && /(未保存的修改|Unsaved changes)/.test(marks.bar || ""),
};

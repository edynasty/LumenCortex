// @screenshot draft-unsaved
// Back at 1440 wide, on General: an unsaved edit, "Agents running at once" to 9. The digit is set in the
// field directly (an input method active on this Mac would compose typed keys). The draft marks the
// General item, the Settings tab (its name says so) and the save bar (AC-G-03, M1-L10).
// Then a real ⌘W closes the Settings tab.
await probe.resize(1440, 900);
probe.click(probe.qa(".settings-page .settings-nav-item").find((el) => /^(通用|General)$/.test(el.textContent.trim())));
const sel = '.settings-page [data-setting="general.concurrency"]';
await probe.wait(() => probe.exists(`${sel} .concurrency-input`), { label: "concurrency field" });
const field = probe.q(`${sel} .concurrency-input`);
const saved = field.value;
probe.type(field, "9");
await probe.wait(() => probe.exists(`${sel} .draft-bar.is-dirty`), { label: "save bar marks the draft" });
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

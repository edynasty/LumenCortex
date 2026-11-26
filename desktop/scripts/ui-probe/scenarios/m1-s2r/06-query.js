// A query by the Chinese name (主题, Theme; the field takes the value directly, see 04) finds the item;
// a click on the result opens it on General, marked, with the focus in it (AC-G-04). Then the English
// name finds the same item, and a real Escape follows.
const field = probe.q(".settings-page .settings-search-input");
probe.type(field, "主题");
await probe.wait(() => probe.qa('.settings-page [role="option"]').length > 0, { label: "主题 results" });
const results = probe.qa('.settings-page [role="option"]').map((el) => el.querySelector(".settings-result-title")?.textContent.trim());
probe.click(probe.qa('.settings-page [role="option"]')[0]);
const item = '.settings-page [data-setting="general.theme"]';
await probe.wait(() => probe.exists(`${item}[data-located]`), { label: "theme item located" });
const clicked = {
  pane: probe.text(".settings-page .settings-head h3"),
  focusInside: probe.q(item).contains(document.activeElement),
  clearedQuery: field.value === "",
};
probe.type(field, "theme");
await probe.wait(() => probe.qa('.settings-page [role="option"]').length > 0, { label: "theme results" });
const english = probe.qa('.settings-page [role="option"]').map((el) => el.querySelector(".settings-result-title")?.textContent.trim());
return {
  results, clicked, english, focused: document.activeElement === field,
  native: [{ action: "key", key: "escape" }],
  pass: /^(主题|Theme)$/.test(results[0] || "") && /^(通用|General)$/.test(clicked.pane || "") && clicked.focusInside && clicked.clearedQuery
    && /^(主题|Theme)$/.test(english[0] || "") && document.activeElement === field,
};

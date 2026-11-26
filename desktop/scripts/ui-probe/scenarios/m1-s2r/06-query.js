// A new query in the field, then a real Escape.
const field = probe.q(".settings-page .settings-search-input");
probe.type(field, "theme");
await probe.wait(() => probe.qa('.settings-page [role="option"]').length > 0, { label: "theme results" });
const results = probe.qa('.settings-page [role="option"]').length;
return {
  results, focused: document.activeElement === field,
  native: [{ action: "key", key: "escape" }],
  pass: results > 0 && document.activeElement === field,
};

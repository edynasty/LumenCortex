// The first real Escape cleared the query, the results gave way to the pane and the field kept the
// focus. Then a second real Escape, with nothing left to clear.
const [escape] = __NATIVE__;
const field = probe.q(".settings-page .settings-search-input");
const state = { query: field.value, focused: document.activeElement === field, results: probe.qa('.settings-page [role="option"]').length };
return {
  escape, ...state,
  native: [{ action: "key", key: "escape" }],
  pass: state.query === "" && state.focused && state.results === 0,
};

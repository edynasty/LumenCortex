// @screenshot pane-result
// The form's Cancel brings the API Key section back (S2R-IR-F02). Then S2R-IR-F03: a search that finds a
// whole pane, "provider" -> Models & providers, names that pane on the result's second line, as results
// inside a pane do, and no longer says "Settings". The query is set in the field directly (see 04).
const section = () => probe.qa(".settings-page .provider-credential").length;
const cancel = probe.qa(".settings-page .provider-form button").find((el) => /^(取消|Cancel)$/.test(el.textContent.trim()));
probe.click(cancel);
await probe.wait(() => !probe.exists(".settings-page .provider-form"), { label: "form closed" });
await probe.wait(() => section() === 1, { label: "API Key section back" });
const field = probe.q(".settings-page .settings-search-input");
probe.type(field, "provider");
await probe.wait(() => probe.qa('.settings-page [role="option"]').length > 0, { label: "provider results" });
await probe.settle();
const results = probe.qa('.settings-page [role="option"]').map((el) => ({
  title: el.querySelector(".settings-result-title")?.textContent.trim(),
  path: el.querySelector(".settings-result-path")?.textContent.trim(),
}));
const pane = results.find((r) => /^(模型与提供商|Models & providers)$/.test(r.title || ""));
return {
  results,
  pass: Boolean(pane) && /^(模型与提供商|Models & providers)( · |$)/.test(pane.path || ""),
};

// @screenshot located
// The real Return opened the second result, Default model, on General: the item was marked, the focus
// moved into it and the query was cleared. The mark in WKWebView (§7.9): the wash holds at full strength
// for ~0.4 s, eases out by 1.2 s, and the mark is gone at 1.5 s. The capture shows the focus in the item.
const keys = __NATIVE__;
await probe.wait(() => window.__s2r.done, { timeout: 4000, label: "located mark sampled" });
const item = probe.q('.settings-page [data-setting="general.defaultModel"]');
const focusInside = Boolean(item && item.contains(document.activeElement));
const pane = probe.text(".settings-page .settings-head h3");
const clearedQuery = probe.q(".settings-page .settings-search-input").value === "";
const samples = window.__s2r.samples;
const max = Math.max(...samples.map((s) => s.a));
const at = (ms) => samples.find((s) => s.t >= ms);
const fade = {
  frames: samples.length,
  max,
  hold380: +(at(380).a / max).toFixed(3),
  mid800: +(at(800).a / max).toFixed(3),
  end1250: at(1250).a,
  markRemovedAt: samples.find((s) => !s.on)?.t ?? null,
  curve: [0, 200, 380, 500, 700, 900, 1100, 1200, 1300].map((ms) => ({ t: at(ms).t, a: at(ms).a })),
};
const fadeOk = max > 0 && fade.hold380 > 0.95 && fade.mid800 > 0.4 && fade.mid800 < 0.95 && fade.end1250 === 0
  && fade.markRemovedAt !== null && fade.markRemovedAt >= 1450 && fade.markRemovedAt <= 1800;
return {
  keys, located: window.__s2r.located, focusInside, pane, clearedQuery, fade,
  pass: window.__s2r.located[0]?.anchor === "general.defaultModel" && focusInside && /^(通用|General)$/.test(pane || "") && clearedQuery && fadeOk,
};

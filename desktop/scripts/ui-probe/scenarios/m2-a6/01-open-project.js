// @reload
// A2-6 (docs/desktop-2.0/module-2-agents/DESIGN.md §6) in the packaged app over the real Core: a session
// that Core stops at a human gate shows the same status word, glyph and tone in the page header as in its
// sidebar row; then, in English, the Inspector's five tabs and the Run pane's permission picker keep their
// words whole at the pane's default and narrowest widths in WKWebView's own font metrics (Chromium
// measured these in visual-tests/inspector-pin.spec.ts; the probe checks the shipping engine).
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-locale", "zh-CN");
setTimeout(() => location.reload(), 50);
return { reloading: true };

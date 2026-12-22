// @reload
// DT-03b gate 4 (DT_FIRST_IMPLEMENTATION_PLAN.md §4): the Shiki highlighter in the packaged app's
// WKWebView. A real run over the real Core answers with fenced tsx / go / css / python / bash blocks
// (the fake model's "[code]"); each block must be highlighted, with every token colour readable on the
// code surface, in the dark theme and then the light one. A grammar WebKit rejects would leave its
// block plain (useHighlight degrades silently), so "highlighted" is checked per block.
await probe.resize(1440, 900);
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-theme", "dark");
setTimeout(() => location.reload(), 50);
return { reloading: true };

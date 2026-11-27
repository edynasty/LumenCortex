// @reload
// S5 (docs/desktop-2.0/LC_DESKTOP_MOTION_SPEC.md §3, §5; acceptance AC-M-04) in the packaged app over the
// real Core: frame intervals in WKWebView while each shell transition runs, with the window wholly on
// screen (@shown), and how often the terminal tells its shell about a new size while its container moves.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

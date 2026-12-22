// @reload
// A2-1b (docs/desktop-2.0/module-2-agents/DESIGN.md §3.8, AC-A-07) in the packaged app over the real Core:
// five sessions, one of them running in this process. Real presses and keys with the window active: a
// row's box and ⌘A select the five; Pin pins them in Core and keeps the selection; a real Esc, with the
// focus where WebKit left it after the press on Pin, clears it. Selected again, Archive archives four
// through Core's UpdateSessionUI and skips the running one, the app's notice says so, and its Undo
// restores the four in Core. Last, ⌘A in the search field selects the field's text.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

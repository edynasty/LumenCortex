// @reload
// S4 (docs/desktop-2.0/module-1-shell/DESIGN.md §8) in the packaged app over the real Core: the command
// palette from View's real ⌘K, Go to File from the real ⌘P over Core's FindFiles, the F6 / ⇧F6 region
// cycle with real function keys, Reset Layout after a real drag of the sidebar edge, the All Tabs filter
// opened with the real mouse, and the close-time width lock in WebKit's own layout.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

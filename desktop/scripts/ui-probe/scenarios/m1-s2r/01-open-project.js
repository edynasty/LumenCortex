// @reload
// S2-R (docs/desktop-2.0/module-1-shell/DESIGN.md §7.6–7.8) in the packaged app over the real Core:
// Settings as a tab from the File menu's real ⌘,; an activity bar without the retired Agents and Plugins
// pages; Settings search driven by real ⌘F, ↓, Return and Escape; Agents and Plugins as Settings panes
// over Core's catalogs; the dark theme and the narrow window.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

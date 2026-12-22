// @reload
// I3-E1 (docs/desktop-2.0/module-3-ide/DESIGN.md §2.5) in the packaged app over the real Core (CORE-REQ-02
// read): the editor code loads only when a file is opened; the file shows Core's text with TextMate
// colours; an edit attempt changes nothing and says why; a change on disk shows when its tab comes back;
// ⌘F stays in the editor while ⌘L and ⌘W belong to LC; Core's reasons for not reading a file are shown;
// both themes after a reload that restores the open editors.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
localStorage.setItem("lcx-theme", "dark");
setTimeout(() => location.reload(), 50);
return { reloading: true };

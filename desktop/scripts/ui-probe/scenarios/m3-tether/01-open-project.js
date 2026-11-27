// @reload
// INN-TETHER (docs/desktop-2.0/module-3-ide/DESIGN.md §4) in the packaged app over the real Core: the IDE
// follows the session brought to the front onto its worktree; a shell keeps the directory it started in
// when the IDE moves; a new shell starts where the IDE is; a pin holds across another session coming to
// the front and across quitting the app; following again goes to the session brought forward last.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

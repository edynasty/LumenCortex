// @reload
// S3 (docs/desktop-2.0/module-1-shell/DESIGN.md §6) in the packaged app over the real Core: the two
// workspaces, the switch through the View menu's keys, the IDE's views on the fixture checkout's real
// files and Git status, the window's one terminal, Focus Pulse from a run that really fails, and the
// IDE's layout after a restart.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

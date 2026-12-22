// @reload
// A2-1 (docs/desktop-2.0/module-2-agents/DESIGN.md §2–§3) in the packaged app over the real Core: All
// Sessions lists what Core stored, files each session in the folder its status says, shows the same
// attention count as the rail, draws the board's four columns, follows a run that ends while the page is
// open without reading Core again, opens a session from a card with the real mouse, and takes the real ⌘F.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

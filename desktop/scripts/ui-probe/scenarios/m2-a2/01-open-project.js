// @reload
// A2-2 (docs/desktop-2.0/module-2-agents/DESIGN.md §4) in the packaged app over the real Core: a new
// project's home page is the centred composer alone; with sessions it gets "Needs you" and "Continue"
// under the composer, built from the same live state as the sidebar and agreeing with its "Needs you"
// group and the rail's count; a run that ends updates its row in place; a real click on a row opens the
// session; a section's "All" opens All Sessions on that folder; the 560 window keeps every row whole.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

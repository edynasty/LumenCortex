// @reload
// A2-5 (docs/desktop-2.0/module-2-agents/DESIGN.md §7) in the packaged app over the real Core: a worktree
// session's delivery checklist at the top of its Changes view. A real commit in the worktree (Core's
// RunShell) touches a file the project checkout also has modified: the checklist says no conflicts is not
// met and Apply is blocked by the dirty main checkout, each with its Core source. The checkout is cleaned
// through Core, a real click on refresh re-reads it, and real clicks on Apply and on the confirmation make
// Core cherry-pick the commit; the handoff item becomes "not applicable", never "verified".
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

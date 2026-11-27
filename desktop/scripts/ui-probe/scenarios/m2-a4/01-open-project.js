// @reload
// A2-4 (docs/desktop-2.0/module-2-agents/DESIGN.md §8) in the packaged app over the real Core: the Agents
// inspector pinned to session A (its own worktree) stays on A while session B (the project checkout) is in
// front: it names A, reads A's data from Core, and a shell command typed in it runs in A's worktree, not
// B's checkout. The pin survives quitting the app, the link brings A forward, and unpinning hands the
// panel back to the tab in front.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

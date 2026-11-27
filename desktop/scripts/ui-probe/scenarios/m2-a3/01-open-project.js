// @reload
// A2-3 (docs/desktop-2.0/module-2-agents/DESIGN.md §5) in the packaged app over the real Core: a session
// seeded with a workflow that has a human gate stops at the gate before its first model request; in the
// IDE the Agents segment's badge counts it; a real click on the badge opens the inbox under it, whose row
// names the gate; a real click on "Approve and continue" makes Core approve the gate and run the session
// to its end (local fake model); the row leaves, the badge goes, and the sidebar and home agree.
localStorage.setItem("lcx-recent-projects", JSON.stringify([__PROJECT__]));
setTimeout(() => location.reload(), 50);
return { reloading: true };

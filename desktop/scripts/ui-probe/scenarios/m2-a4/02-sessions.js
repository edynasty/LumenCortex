// @reload
// @timeout 30000
// Two sessions through the real Core, neither started (no model request): A in a worktree of its own, B in
// the project checkout. Creating a session sends no run event, so the page is reloaded to list them (as
// opening the project would).
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
const a = await api.CreateSessionWithRuntime("Alpha pinned worktree", [], "worktree", "HEAD");
const b = await api.CreateSession("Bravo in front");
localStorage.setItem("lcx-probe-m2a4", JSON.stringify({ a: a.id, b: b.id }));
setTimeout(() => location.reload(), 50);
return { a: a.id, b: b.id, reloading: true };

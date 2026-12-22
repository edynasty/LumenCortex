// @reload
// @timeout 30000
// Two sessions through the real Core, neither started (no model request): W in a worktree of its own, L
// in the project checkout (only its shell is used, to change the checkout through Core). In W's worktree,
// through Core's RunShell: a real commit to docs/notes.md, then an uncommitted change to src/app.ts, which
// the fixture's checkout also has uncommitted (Core's WorktreeConflicts compares uncommitted files).
// Creating a session sends no run event, so the page is reloaded to list them.
const api = probe.api;
await probe.wait(() => probe.exists('.lc-window > .toolbar [role="tablist"]'), { timeout: 20000, label: "tab strip" });
const w = await api.CreateSessionWithRuntime("Deliver the probe change", [], "worktree", "HEAD");
const l = await api.CreateSession("Probe checkout maintenance");
const commit = await api.RunShell(
  w.id,
  "printf 'Delivered by the probe.\\n' >> docs/notes.md && git add docs/notes.md && git commit -qm 'Deliver probe change'"
    + " && printf \"export const app = () => 'worktree draft';\\n\" > src/app.ts",
);
const inspection = await api.InspectSessionWorktree(w.id);
localStorage.setItem("lcx-probe-m2a5", JSON.stringify({ w: w.id, l: l.id }));
setTimeout(() => location.reload(), 50);
return {
  w: w.id, l: l.id, commitExit: commit.exitCode,
  worktree: { exists: inspection.exists, role: inspection.role, dirty: inspection.dirtyFiles ?? [], unapplied: inspection.unappliedCommits ?? [] },
  reloading: true,
  pass: commit.exitCode === 0 && inspection.exists && JSON.stringify(inspection.dirtyFiles ?? []) === JSON.stringify(["src/app.ts"]),
};

// The project is trusted from the start: it creates a session worktree (worktrees.attach), which Core 1.7 refuses in an
// untrusted workspace (DT-08: the app reaches Core only through the daemon's Host API).
export default async function setup() {
  return { trustProjects: true };
}

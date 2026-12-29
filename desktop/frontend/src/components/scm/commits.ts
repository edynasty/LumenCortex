/** Core lists a commit as "sha message"; an old host may name only the sha. */
export function commitParts(commit: string): { sha: string; message: string } {
  const space = commit.indexOf(" ");
  return space < 0 ? { sha: commit.slice(0, 7), message: "" } : { sha: commit.slice(0, Math.min(space, 7)), message: commit.slice(space).trim() };
}

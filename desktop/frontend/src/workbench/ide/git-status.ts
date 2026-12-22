/*
 * The project checkout's `git status` as the IDE shows it (VS Code's Source Control and Explorer
 * decorations). Core reports each path with its index and worktree codes (porcelain v1); one path can
 * have both a staged and an unstaged change.
 */
import type { GitFileStatus } from "../../types";
import type { DiffScope } from "./resources";

export type ChangeTone = "modified" | "added" | "deleted" | "untracked" | "conflict" | "renamed";

export type Change = { path: string; scope: DiffScope; letter: string; tone: ChangeTone };

const CONFLICT_PAIRS: Record<string, true> = { DD: true, AU: true, UD: true, UA: true, DU: true, AA: true, UU: true };

function tone(code: string): ChangeTone {
  switch (code) {
    case "A": return "added";
    case "D": return "deleted";
    case "R": case "C": return "renamed";
    case "U": return "conflict";
    case "?": return "untracked";
    default: return "modified";
  }
}

/** Staged changes and working-tree changes, each in Core's order. A conflicted path is one working-tree change. */
export function splitChanges(files: readonly GitFileStatus[]): { staged: Change[]; unstaged: Change[] } {
  const staged: Change[] = [];
  const unstaged: Change[] = [];
  for (const file of files) {
    if (CONFLICT_PAIRS[`${file.index}${file.worktree}`]) {
      unstaged.push({ path: file.path, scope: "worktree", letter: "!", tone: "conflict" });
      continue;
    }
    if (file.index === "?" && file.worktree === "?") {
      unstaged.push({ path: file.path, scope: "worktree", letter: "U", tone: "untracked" });
      continue;
    }
    if (file.index !== " " && file.index !== "?" && file.index !== "!") {
      staged.push({ path: file.path, scope: "staged", letter: file.index, tone: tone(file.index) });
    }
    if (file.worktree !== " " && file.worktree !== "!") {
      unstaged.push({ path: file.path, scope: "worktree", letter: file.worktree, tone: tone(file.worktree) });
    }
  }
  return { staged, unstaged };
}

/**
 * One decoration per path for the Explorer: the working-tree change wins over the staged one (it is
 * what the file on disk shows), and every directory above a changed path is marked.
 */
export function decorations(files: readonly GitFileStatus[]): { files: Map<string, Change>; dirs: Set<string> } {
  const { staged, unstaged } = splitChanges(files);
  const byPath = new Map<string, Change>();
  for (const change of staged) byPath.set(change.path, change);
  for (const change of unstaged) byPath.set(change.path, change);
  const dirs = new Set<string>();
  for (const path of byPath.keys()) {
    const parts = path.replace(/\/+$/, "").split("/");
    for (let i = 1; i < parts.length; i += 1) dirs.add(parts.slice(0, i).join("/"));
  }
  return { files: byPath, dirs };
}

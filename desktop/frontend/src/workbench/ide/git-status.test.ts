import { describe, expect, it } from "vitest";
import { decorations, splitChanges } from "./git-status";

const file = (path: string, index: string, worktree: string) => ({ path, index, worktree });

describe("splitChanges", () => {
  it("puts a partly staged path in both lists, with each side's own letter", () => {
    const { staged, unstaged } = splitChanges([file("a.ts", "M", "M"), file("b.ts", "A", " "), file("c.ts", " ", "D")]);
    expect(staged).toEqual([
      { path: "a.ts", scope: "staged", letter: "M", tone: "modified" },
      { path: "b.ts", scope: "staged", letter: "A", tone: "added" },
    ]);
    expect(unstaged).toEqual([
      { path: "a.ts", scope: "worktree", letter: "M", tone: "modified" },
      { path: "c.ts", scope: "worktree", letter: "D", tone: "deleted" },
    ]);
  });

  it("shows an untracked path as one working-tree change and a conflict as one unmerged change", () => {
    const { staged, unstaged } = splitChanges([file("new.md", "?", "?"), file("both.go", "U", "U"), file("gone.go", "D", "D")]);
    expect(staged).toEqual([]);
    expect(unstaged.map((change) => [change.path, change.letter, change.tone])).toEqual([
      ["new.md", "U", "untracked"],
      ["both.go", "!", "conflict"],
      ["gone.go", "!", "conflict"],
    ]);
  });
});

describe("decorations", () => {
  it("marks the working-tree change over the staged one, and every directory above a change", () => {
    const { files, dirs } = decorations([file("src/app/a.ts", "A", "M"), file("docs/x.md", "?", "?")]);
    expect(files.get("src/app/a.ts")?.letter).toBe("M");
    expect(files.get("docs/x.md")?.tone).toBe("untracked");
    expect([...dirs].sort()).toEqual(["docs", "src", "src/app"]);
  });
});

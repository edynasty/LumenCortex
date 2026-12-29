import { describe, expect, it } from "vitest";
import { newFileHunks, parseHunks, splitPatch } from "./patch";

const lines = (text: string) => parseHunks(text).flatMap((hunk) => hunk.lines);

describe("splitPatch", () => {
  it("counts each file and reads its path, a new and a deleted one included", () => {
    const files = splitPatch([
      "diff --git a/a.go b/a.go", "index 1..2 100644", "--- a/a.go", "+++ b/a.go", "@@ -1,2 +1,2 @@", " x", "-old", "+new",
      "diff --git a/new.md b/new.md", "new file mode 100644", "--- /dev/null", "+++ b/new.md", "@@ -0,0 +1 @@", "+hi",
      "diff --git a/gone.ts b/gone.ts", "deleted file mode 100644", "--- a/gone.ts", "+++ /dev/null", "@@ -1 +0,0 @@", "-bye", "",
    ].join("\n"));
    expect(files.map(({ path, kind, added, removed }) => [path, kind, added, removed])).toEqual([
      ["a.go", "modified", 1, 1], ["new.md", "added", 1, 0], ["gone.ts", "deleted", 0, 1],
    ]);
  });

  it("is not misled by changed lines that look like headers", () => {
    const [file, ...rest] = splitPatch([
      "diff --git a/q.sql b/q.sql", "--- a/q.sql", "+++ b/q.sql", "@@ -1,2 +1,2 @@", "--- a comment", "+++ counter", " diff --git a/x b/x",
    ].join("\n"));
    expect(rest).toEqual([]);
    expect(file).toMatchObject({ path: "q.sql", added: 1, removed: 1 });
    expect(lines(file.text).map((line) => line.text)).toEqual(["-- a comment", "++ counter", "diff --git a/x b/x"]);
  });

  it("reads renames with spaces, quoted paths and a rename without a hunk", () => {
    const files = splitPatch([
      "diff --git a/old name.ts b/new name.ts", "similarity index 90%", "rename from old name.ts", "rename to new name.ts", "--- a/old name.ts\t", "+++ b/new name.ts\t", "@@ -1 +1 @@", "-a", "+b",
      "diff --git a/one b/two", "similarity index 100%", "rename from one", "rename to two",
      "diff --git \"a/\\345\\217\\221.md\" \"b/\\345\\217\\221.md\"", "old mode 100644", "new mode 100755", "",
    ].join("\n"));
    expect(files.map(({ path, oldPath, kind }) => [path, oldPath, kind])).toEqual([
      ["new name.ts", "old name.ts", "renamed"], ["two", "one", "renamed"], ["发.md", undefined, "modified"],
    ]);
    expect(files[2].mode).toEqual({ from: "100644", to: "100755" });
    expect(parseHunks(files[1].text)).toEqual([]);
  });

  it("knows a binary file and takes nothing from an empty answer", () => {
    expect(splitPatch("diff --git a/i.png b/i.png\nindex 1..2 100644\nBinary files a/i.png and b/i.png differ\n")[0]).toMatchObject({ path: "i.png", binary: true });
    expect(splitPatch("")).toEqual([]);
    expect(splitPatch("\n")).toEqual([]);
  });
});

describe("parseHunks", () => {
  it("numbers both sides and keeps the end-of-file note with its line", () => {
    expect(lines("@@ -4,2 +4,3 @@ func a()\n keep\n-old\n\\ No newline at end of file\n+new\n+more\n\\ No newline at end of file\n")).toEqual([
      { kind: "context", text: "keep", oldLine: 4, newLine: 4 },
      { kind: "delete", text: "old", oldLine: 5, noEol: true },
      { kind: "add", text: "new", newLine: 5 },
      { kind: "add", text: "more", newLine: 6, noEol: true },
    ]);
  });

  it("takes CR off the text and remembers it", () => {
    const [before, after] = lines("@@ -1 +1 @@\r\n-same\r\n+same\n");
    expect(before).toMatchObject({ text: "same", cr: true });
    expect(after.text).toBe("same");
    expect(after.cr).toBeUndefined();
  });

  it("fills in an empty kept line whose space was cut, and takes no line from the patch's own end", () => {
    expect(lines("@@ -1,9 +1,9 @@\n a\n\n b\n").map((line) => line.text)).toEqual(["a", "", "b"]);
  });

  it("reads a combined diff: a sign in any parent's column decides", () => {
    const text = "diff --cc m.go\nindex 1,2..3\n--- a/m.go\n+++ b/m.go\n@@@ -1,2 -1,2 +1,3 @@@\n  both\n- ours\n -theirs\n++merged\n+ kept\n";
    expect(lines(text).map(({ kind, text: code }) => [kind, code])).toEqual([["context", "both"], ["delete", "ours"], ["delete", "theirs"], ["add", "merged"], ["add", "kept"]]);
    expect(splitPatch(text)[0]).toMatchObject({ path: "m.go", added: 2, removed: 2 });
  });

  it("gives an untracked file's lines, and none for an empty one", () => {
    expect(newFileHunks("a\n\nb")[0].lines).toEqual([
      { kind: "add", text: "a", newLine: 1 }, { kind: "add", text: "", newLine: 2 }, { kind: "add", text: "b", newLine: 3, noEol: true },
    ]);
    expect(newFileHunks("")).toEqual([]);
  });
});

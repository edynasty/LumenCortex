import { describe, expect, it } from "vitest";
import { diffStats, parseUnifiedDiff, splitDiffRows, wordChanges } from "./diff";

describe("review diff parser", () => {
  const patch = [
    "diff --git a/demo.txt b/demo.txt",
    "--- a/demo.txt",
    "+++ b/demo.txt",
    "@@ -1,2 +1,2 @@",
    "-before",
    "+after",
    " keep",
  ].join("\n");

  it("parses line numbers and statistics", () => {
    const lines = parseUnifiedDiff(patch);
    expect(diffStats(lines)).toEqual({ additions: 1, deletions: 1 });
    expect(lines.find((line) => line.kind === "delete")).toMatchObject({ oldLine: 1, text: "before" });
    expect(lines.find((line) => line.kind === "add")).toMatchObject({ newLine: 1, text: "after" });
    expect(lines.find((line) => line.kind === "context")).toMatchObject({ oldLine: 2, newLine: 2, text: "keep" });
  });

  it("pairs adjacent delete/add lines for split layout", () => {
    const rows = splitDiffRows(parseUnifiedDiff(patch));
    const changed = rows.find((row) => row.left?.kind === "delete");
    expect(changed?.left?.text).toBe("before");
    expect(changed?.right?.text).toBe("after");
  });

  it("drops the file header and keeps hunk headers and in-hunk notes", () => {
    const lines = parseUnifiedDiff(`${patch}\n\\ No newline at end of file\n`);
    expect(lines.filter((line) => line.kind === "meta").map((line) => line.text)).toEqual([
      "@@ -1,2 +1,2 @@",
      "\\ No newline at end of file",
    ]);
  });

  it("counts in-hunk lines that start with -- or ++ as changes", () => {
    const lines = parseUnifiedDiff(["--- a/x.sql", "+++ b/x.sql", "@@ -1 +1 @@", "--- old comment", "+++ new comment"].join("\n"));
    expect(lines.filter((line) => line.kind !== "meta").map((line) => [line.kind, line.text])).toEqual([
      ["delete", "-- old comment"],
      ["add", "++ new comment"],
    ]);
  });
});

describe("wordChanges (INN-04)", () => {
  const spans = (patch: string) => {
    const lines = parseUnifiedDiff(patch);
    return lines.filter((line) => line.kind !== "meta").map((line) => {
      const span = wordChanges(lines).get(line);
      return span ? line.text.slice(span[0], span[1]) : null;
    });
  };

  it("marks the whole changed words of a single-line edit on both sides", () => {
    expect(spans("@@ -1 +1 @@\n-const timeout = 300;\n+const timeout = 1500;")).toEqual(["300", "1500"]);
    expect(spans("@@ -1 +1 @@\n-if (userName) {\n+if (userId) {")).toEqual(["userName", "userId"]);
    // A pure insertion marks only what was added.
    expect(spans("@@ -1 +1 @@\n-call(a)\n+call(a, b)")).toEqual(["", ", b"]);
  });

  it("marks nothing in a run of several changed lines, a rewrite, or an emptied line", () => {
    expect(spans("@@ -1,2 +1,2 @@\n-a = 1\n-b = 2\n+a = 3\n+b = 4")).toEqual([null, null, null, null]);
    expect(spans("@@ -1 +1 @@\n-return compute(left)\n+throw new Error(\"x\")")).toEqual([null, null]);
    expect(spans("@@ -1 +1 @@\n-x\n+")).toEqual([null, null]);
  });
});

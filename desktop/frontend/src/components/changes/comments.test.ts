import { describe, expect, it } from "vitest";
import { anchorOf, composeInstruction, placeOf, type Anchor, type Comment } from "./comments";
import { parseHunks } from "./patch";
import { buildRows } from "./rows";

const WORDS = { removedLines: "removed lines", codeChanged: "changed since" };
const patch = (start: number, ...rows: string[]) => parseHunks([`@@ -${start},9 +${start},9 @@`, ...rows].join("\n"));
const HUNKS = patch(10, " one", "-two", "+TWO", " three", " four");
const rowsOf = (mode: "unified" | "split") => buildRows(HUNKS, mode, { canUnfold: false }).rows;

describe("anchorOf", () => {
  it("is about the new side when the range covers both, and quotes what was removed", () => {
    // Row 0 is the folded start of the file.
    expect(anchorOf("a.go", rowsOf("unified"), 4, 1)).toEqual({ path: "a.go", side: "new", start: 10, end: 12, lines: ["one", "TWO", "three"], quote: [" one", "-two", "+TWO", " three"] });
  });

  it("stays on the removed side when only that was picked", () => {
    expect(anchorOf("a.go", rowsOf("unified"), 2, 2)).toMatchObject({ side: "old", start: 11, end: 11, quote: ["-two"] });
    expect(anchorOf("a.go", rowsOf("split"), 1, 2, "old")).toMatchObject({ side: "old", start: 10, end: 11, quote: [" one", "-two"] });
  });

  it("is nothing on a folded stretch", () => {
    expect(anchorOf("a.go", rowsOf("unified"), 0, 3)).toBeUndefined();
  });
});

describe("placeOf", () => {
  const anchor = anchorOf("a.go", rowsOf("unified"), 3, 4) as Anchor;

  it("follows the code when lines are added above it", () => {
    expect(placeOf(anchor, patch(14, " one", "+TWO", " three"))).toEqual({ state: "here", start: 15, end: 16 });
  });

  it("says the code is gone when its lines read differently, and folded when they are not shown", () => {
    expect(placeOf(anchor, patch(10, " one", "+2", " three"))).toEqual({ state: "gone" });
    expect(placeOf(anchor, patch(200, " other"))).toEqual({ state: "folded" });
  });

  it("does not attach a comment on blank lines to other blank lines", () => {
    const blank: Anchor = { path: "a", side: "new", start: 11, end: 11, lines: [""], quote: ["+"] };
    expect(placeOf(blank, patch(10, " one", " x", " "))).toEqual({ state: "gone" });
  });
});

describe("composeInstruction", () => {
  const comment = (anchor: Partial<Anchor>, text: string): Comment => ({ id: "c1", text, anchor: { path: "a.md", side: "new", start: 3, end: 4, lines: [], quote: ["+x"], ...anchor } });

  it("names file, lines, side and code, by where the code stands now", () => {
    expect(composeInstruction(" Overall ", [
      { comment: comment({}, "Split this"), place: { state: "here", start: 7, end: 8 } },
      { comment: comment({ side: "old", end: 3, quote: ["-y"] }, "Keep it"), place: { state: "gone" } },
    ], WORDS)).toBe("Overall\n\n1. a.md:7-8\n```diff\n+x\n```\nSplit this\n\n2. a.md:3 (removed lines, changed since)\n```diff\n-y\n```\nKeep it");
  });

  it("keeps quoted code inside its fence, and a huge line short", () => {
    const text = composeInstruction("", [{ comment: comment({ quote: ["+````", `+${"z".repeat(9_000)}`] }, "t"), place: { state: "folded" } }], WORDS);
    expect(text).toContain("`````diff\n+````\n");
    expect(text.length).toBeLessThan(600);
  });
});

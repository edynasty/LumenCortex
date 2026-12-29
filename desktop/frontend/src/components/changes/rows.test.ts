import { describe, expect, it } from "vitest";
import { parseHunks } from "./patch";
import { buildRows, columnsOf, fitsText, heightOf, isGap, pairLines, withoutBlankChanges, type Row, type Unfolded } from "./rows";

const shape = (rows: readonly Row[]) => rows.map((row) => isGap(row) ? `~${row.from}-${row.to ?? ""}` : `${row.left?.oldLine ?? "."}|${row.right?.newLine ?? "."}`);
const line = (kind: "add" | "delete", text: string) => ({ kind, text });

const TWO = parseHunks(["@@ -10,3 +10,4 @@", " a", "-b", "+B", "+new", " c", "@@ -30,4 +31,4 @@", "-x", "+X", " 1", " 2", " 3"].join("\n"));

describe("buildRows", () => {
  it("folds what lies between hunks and leaves the end open only where it can be read", () => {
    expect(shape(buildRows(TWO, "unified", { canUnfold: true }).rows)).toEqual(["~1-9", "10|10", "11|.", ".|11", ".|12", "12|13", "~14-30", "30|.", ".|31", "31|32", "32|33", "33|34", "~35-"]);
    expect(shape(buildRows(TWO, "split", { canUnfold: false }).rows)).toEqual(["~1-9", "10|10", "11|11", ".|12", "12|13", "~14-30", "30|31", "31|32", "32|33", "33|34"]);
  });

  it("unfolds from either end with both sides' numbers, and drops a gap that is used up", () => {
    const text = Array.from({ length: 40 }, (_, i) => `line ${i + 1}`);
    const open = (gaps: [number, { top: number; bottom: number }][]): Unfolded => ({ text, gaps: new Map(gaps), lines: new Map() });
    const partly = shape(buildRows(TWO, "unified", { canUnfold: true, unfolded: open([[14, { top: 2, bottom: 1 }]]) }).rows);
    expect(partly.slice(6, 10)).toEqual(["13|14", "14|15", "~16-29", "29|30"]);
    const whole = shape(buildRows(TWO, "unified", { canUnfold: true, unfolded: open([[1, { top: Infinity, bottom: 0 }], [14, { top: 10, bottom: 10 }], [35, { top: 20, bottom: 0 }]]) }).rows);
    expect(whole.some((row) => row.startsWith("~"))).toBe(false);
    expect(whole).toHaveLength(9 + 5 + 17 + 5 + 6);
    expect(whole.at(-1)).toBe("39|40");
  });

  it("has nothing to show for no hunks", () => {
    expect(buildRows([], "split", { canUnfold: true })).toMatchObject({ rows: [], changes: [] });
  });

  it("refuses to unfold from a file that was written again since", () => {
    const text = Array.from({ length: 40 }, () => "");
    for (const hunk of TWO) for (const item of hunk.lines) if (item.newLine) text[item.newLine - 1] = item.text;
    expect(fitsText(TWO, text)).toBe(true);
    text.splice(5, 1);
    expect(fitsText(TWO, text)).toBe(false);
  });
});

describe("pairLines", () => {
  it("does not let an inserted line shift the pairs after it", () => {
    const removed = [line("delete", "const width = 10;"), line("delete", "const height = 20;")];
    const added = [line("add", "// sizes"), line("add", "const width = 12;"), line("add", "const height = 24;")];
    expect(pairLines(removed, added)).toEqual([[0, 1], [1, 2]]);
  });

  it("pairs a huge block in order instead of trying every pair", () => {
    const many = Array.from({ length: 5_000 }, (_, i) => line("delete", `row ${i}`));
    expect(pairLines(many, many.slice(1))).toHaveLength(4_999);
  });
});

describe("withoutBlankChanges", () => {
  it("shows a re-indented line as kept and keeps the real change beside it", () => {
    const [hunk] = withoutBlankChanges(parseHunks("@@ -1,2 +1,3 @@\n-a( )\n-b\n+  a()\n+\n+c\n"));
    expect(hunk.lines.map(({ kind, text, oldLine, newLine }) => [kind, text, oldLine, newLine])).toEqual([
      ["context", "  a()", 1, 1], ["delete", "b", 2, undefined], ["context", "", undefined, 2], ["add", "c", undefined, 3],
    ]);
  });

  it("leaves out a hunk whose only change is blanks", () => {
    expect(withoutBlankChanges(parseHunks("@@ -1 +1 @@\n-\tx\n+  x\n"))).toEqual([]);
  });
});

describe("the room held for rows", () => {
  it("counts tabs and wide characters, and one line of a huge text only as far as it is drawn", () => {
    expect(columnsOf("\ta中")).toBe(7);
    const { rows } = buildRows(parseHunks(`@@ -1 +1 @@\n-${"x".repeat(200_000)}\n+中中中中中`), "unified", { canUnfold: false });
    expect(heightOf(rows, 1, 2, 8)).toBe(40);
    expect(heightOf(rows, 0, 1, 100)).toBe(600);
    expect(heightOf(rows, 0, 2, undefined)).toBe(40);
  });
});

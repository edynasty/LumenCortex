import { describe, expect, it } from "vitest";
import { MAX_HIGHLIGHT_CHARS, MAX_HIGHLIGHT_LINES, SLICE_LINES, highlight, peekHighlight, progressiveHighlight, withinHighlightBudget } from "./highlight";

const join = (line: { content: string }[]) => line.map((token) => token.content).join("");

describe("highlight", () => {
  it("colours code in both themes and keeps every character of every line", async () => {
    const code = 'package main\n\n// Greets.\nfunc main() {\n\tfmt.Println("hi", 42)\n}';
    const lines = await highlight(code, "go");
    expect(lines).toBeDefined();
    expect(lines!.map(join)).toEqual(code.split("\n"));
    const keyword = lines![3].find((token) => token.content === "func");
    expect(keyword?.dark).toMatch(/^#[0-9a-f]{6}/);
    expect(keyword?.light).toMatch(/^#[0-9a-f]{6}/);
    expect(keyword?.dark).not.toBe(keyword?.light);
    expect(lines![2].some((token) => token.italic || token.dark === "#6a9955")).toBe(true);
    expect(peekHighlight(code, "go")).toBe(lines);
  });

  it("keeps a comment that spans lines in colour on its later lines", async () => {
    const lines = await highlight("/*\n still a comment\n*/\nconst x = 1;", "typescript");
    const inside = lines![1].find((token) => token.content.includes("still"));
    expect(inside?.dark).toBe(lines![0][0].dark);
  });

  it("draws a stock colour that fails contrast in its replacement", async () => {
    // Light+ colours comments #008000, under 4.5:1 on the code block (lib/highlight-colours.ts).
    const lines = await highlight("// note\nconst x = 1;", "typescript");
    expect(lines![0][0].light).toBe("#007b00");
    expect(lines![0][0].dark).toBe("#6a9955");
  });

  it("carries a construct across slices", async () => {
    // The comment opens on the slice's last line and closes in the next one.
    const code = [...Array.from({ length: SLICE_LINES - 1 }, (_, i) => `const a${i} = ${i};`), "/* opens here", "still inside */", "const after = 1;"].join("\n");
    const lines = await highlight(code, "typescript");
    expect(lines).toHaveLength(SLICE_LINES + 2);
    const opening = lines![SLICE_LINES - 1][0];
    const inside = lines![SLICE_LINES].find((token) => token.content.includes("still"));
    expect(inside?.dark).toBe(opening.dark);
    expect(lines![SLICE_LINES + 1].find((token) => token.content === "const")?.dark).not.toBe(opening.dark);
  });

  it("shows plain what it cannot or should not colour", async () => {
    expect(await highlight("int main() {}", "cpp")).toBeUndefined();
    expect(await highlight("x", "brainfuck")).toBeUndefined();
    expect(await highlight("x", "text")).toBeUndefined();
    expect(await highlight("a\n".repeat(MAX_HIGHLIGHT_LINES + 1), "typescript")).toBeUndefined();
  });

  it("accepts both exact limits, counting the final open line and rejecting one more unit", async () => {
    const code = "\n".repeat(MAX_HIGHLIGHT_LINES - 1).padEnd(MAX_HIGHLIGHT_CHARS, "x");
    expect(withinHighlightBudget(code)).toBe(true);
    expect(withinHighlightBudget(code, MAX_HIGHLIGHT_LINES)).toBe(true);
    expect(await highlight(`${code}x`, "typescript")).toBeUndefined();
    expect(await highlight("\n".repeat(MAX_HIGHLIGHT_LINES), "typescript")).toBeUndefined();
  });

  it("leaves an unusually long line plain without losing the code or its neighbours' colours", async () => {
    const code = `const before = 0;\nconst long = '${"a".repeat(1000)}';\nconst after = 1;`;
    const lines = await highlight(code, "typescript");
    expect(lines!.map(join)).toEqual(code.split("\n"));
    expect(lines![1].some((token) => token.dark || token.light)).toBe(false);
    expect(lines![2].some((token) => token.dark && token.light)).toBe(true);
  });

  it("stops before a pending slice, resumes for another reader, and never caches a cancelled block", async () => {
    const source = Array.from({ length: SLICE_LINES + 1 }, (_, index) => `// cancel ${index}`);
    const code = source.join("\n");
    let live = true;
    const cancelled = highlight(code, "typescript", () => live);
    live = false;
    expect(await cancelled).toBeUndefined();
    expect(peekHighlight(code, "typescript")).toBeUndefined();

    const document = progressiveHighlight(source, "typescript");
    live = true;
    const first = document.upTo(Infinity, () => live);
    live = false;
    await first;
    expect(document.lines).toHaveLength(0);
    await document.upTo(Infinity, () => document.lines.length < SLICE_LINES);
    expect(document.lines).toHaveLength(SLICE_LINES);
    const opening = document.lines[0];
    live = true;
    const leaving = document.upTo(Infinity, () => live);
    const staying = document.upTo(Infinity);
    live = false;
    await Promise.all([leaving, staying]);
    expect(document.lines[0]).toBe(opening);
    expect(document.lines.map(join)).toEqual(source);
  });

  it("answers the same code from its cache, synchronously through peekHighlight", async () => {
    // The time budget (gate 3, DT_FIRST_IMPLEMENTATION_PLAN.md §4) is measured in a browser, not here:
    // a wall-clock bound in a parallel unit run is not deterministic.
    const code = Array.from({ length: 100 }, (_, i) => `export function f${i}(value: number): string { return \`\${value * ${i}}\`; } // ${i}`).join("\n");
    expect(peekHighlight(code, "typescript")).toBeUndefined();
    const lines = await highlight(code, "typescript");
    expect(lines).toHaveLength(100);
    expect(peekHighlight(code, "typescript")).toBe(lines);
    expect(await highlight(code, "typescript")).toBe(lines);
  });
});

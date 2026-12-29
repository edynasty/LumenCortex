/*
 * Comments on lines of a change: what one is attached to, where it stands after the code moved, and the
 * instruction the agent gets. A comment keeps the code it was written about; it is never re-attached to
 * code that differs.
 */
import type { DiffLine, Hunk } from "./patch";
import { isGap, type Row, type Unfolded } from "./rows";

export type Side = "old" | "new";

export type Anchor = {
  path: string;
  side: Side;
  /** The first and last line on that side when the comment was written. */
  start: number;
  end: number;
  /** That side's lines, start to end. */
  lines: string[];
  /** The rows as the diff showed them, each with its sign. */
  quote: string[];
};

export type Comment = { id: string; anchor: Anchor; text: string };

/**
 * `here`: the code stands at these lines. `folded`: its lines are not part of the change that is shown.
 * `gone`: the lines are shown and are not that code any more.
 */
export type Place = { state: "here"; start: number; end: number } | { state: "folded" } | { state: "gone" };

const numberOn = (line: DiffLine, side: Side) => (side === "old" ? line.oldLine : line.newLine);

/** The rows [a, b] as an anchor. Rows past a folded stretch are left out, so its numbers name its code. */
export function anchorOf(path: string, rows: readonly Row[], a: number, b: number, side?: Side): Anchor | undefined {
  const step = b >= a ? 1 : -1;
  const picked: { left?: DiffLine; right?: DiffLine }[] = [];
  for (let i = a; step > 0 ? i <= b : i >= b; i += step) {
    const row = rows[i];
    if (!row || isGap(row)) break;
    picked.push(row);
  }
  if (step < 0) picked.reverse();
  const of = (which: Side) => picked.flatMap((row) => {
    const line = which === "old" ? row.left : row.right;
    return line ? [line] : [];
  });
  // A range over both sides is about the code as it is now; the quote still shows what was removed.
  const chosen = side ?? (of("new").length > 0 ? "new" : "old");
  const lines = of(chosen);
  if (lines.length === 0) return undefined;
  const quote = side
    ? lines.map((line) => sign(line) + line.text)
    : picked.flatMap((row) => (row.left === row.right ? [row.left] : [row.left, row.right])).flatMap((line) => (line ? [sign(line) + line.text] : []));
  return {
    path,
    side: chosen,
    start: numberOn(lines[0], chosen)!,
    end: numberOn(lines[lines.length - 1], chosen)!,
    lines: lines.map((line) => line.text),
    quote,
  };
}

const sign = (line: DiffLine) => (line.kind === "add" ? "+" : line.kind === "delete" ? "-" : " ");

/** Where the anchored code stands in a file's hunks now. */
export function placeOf(anchor: Anchor, hunks: readonly Hunk[], unfolded?: Unfolded): Place {
  const { side, start, lines } = anchor;
  const text = new Map<number, string>();
  if (unfolded && side === "new") unfolded.text.forEach((line, index) => text.set(index + 1, line));
  for (const hunk of hunks) {
    for (const line of hunk.lines) {
      const number = numberOn(line, side);
      if (number !== undefined) text.set(number, line.text);
    }
  }
  const at = (from: number) => lines.every((line, index) => text.get(from + index) === line);
  if (at(start)) return { state: "here", start, end: start + lines.length - 1 };
  // Moved: the nearest place with the same code. Blank lines are everywhere and name none.
  if (lines.some((line) => line.trim())) {
    let nearest: number | undefined;
    for (const [number, line] of text) {
      if (line !== lines[0] || (nearest !== undefined && Math.abs(number - start) >= Math.abs(nearest - start))) continue;
      if (at(number)) nearest = number;
    }
    if (nearest !== undefined) return { state: "here", start: nearest, end: nearest + lines.length - 1 };
  }
  return lines.some((_, index) => text.has(start + index)) ? { state: "gone" } : { state: "folded" };
}

/** The row a comment stands under: the last one that shows its end line. */
export function rowOf(rows: readonly Row[], side: Side, line: number): number {
  return rows.findLastIndex((row) => {
    if (isGap(row)) return false;
    const shown = side === "old" ? row.left : row.right;
    return shown !== undefined && numberOn(shown, side) === line;
  });
}

const MAX_QUOTE_LINES = 40;
const MAX_QUOTE_CHARS = 400;

function quoted(quote: readonly string[]): string {
  const lines = quote.length > MAX_QUOTE_LINES ? [...quote.slice(0, MAX_QUOTE_LINES - 10), "…", ...quote.slice(-9)] : quote;
  const body = lines.map((line) => (line.length > MAX_QUOTE_CHARS ? `${line.slice(0, MAX_QUOTE_CHARS)}…` : line)).join("\n");
  // Longer than any run of backticks in the code, so the code cannot close its own fence.
  const fence = "`".repeat(Math.max(3, ...[...body.matchAll(/`+/g)].map((run) => run[0].length + 1)));
  return `${fence}diff\n${body}\n${fence}`;
}

export type InstructionWords = { removedLines: string; codeChanged: string };

/** All comments and the general remark as one instruction: file, side, lines, the code and the words. */
export function composeInstruction(note: string, comments: readonly { comment: Comment; place: Place }[], words: InstructionWords): string {
  const parts = note.trim() ? [note.trim()] : [];
  comments.forEach(({ comment: { anchor, text }, place }, index) => {
    const { start, end } = place.state === "here" ? place : anchor;
    const tags = [anchor.side === "old" && words.removedLines, place.state === "gone" && words.codeChanged].filter(Boolean);
    const where = `${anchor.path}:${start}${end > start ? `-${end}` : ""}${tags.length > 0 ? ` (${tags.join(", ")})` : ""}`;
    parts.push(`${index + 1}. ${where}\n${quoted(anchor.quote)}\n${text.trim()}`);
  });
  return parts.join("\n\n");
}

/** What the instruction is about, for its first line: the files by name while they are few. */
export function instructionSubject(paths: readonly string[]): string {
  const files = [...new Set(paths)];
  if (files.length === 0) return "the current changes";
  return files.length <= 3 ? files.join(", ") : `${files.length} files`;
}

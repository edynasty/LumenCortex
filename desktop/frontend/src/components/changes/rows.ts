/*
 * What a file's section shows, from its hunks: the rows of the unified or the split layout, the folded
 * stretches between them, and the pieces they are drawn in. Pure, and built only for a file in view.
 */
import { commonPairs } from "./common";
import type { DiffLine, Hunk } from "./patch";
import { likeness } from "./words";

export type DiffMode = "unified" | "split";

/**
 * One row. A kept line stands on both sides; the unified layout gives a removed and an added line a row
 * each, the split one puts them beside each other.
 */
export type LineRow = {
  left?: DiffLine;
  right?: DiffLine;
  /** The run of kept and changed lines this row is in: what is highlighted, and selected, as one text. */
  segment: number;
};

/** Unchanged lines that are folded away, by their numbers on the new side. */
export type GapRow = {
  /** Its first line before anything was unfolded: what an unfolding is remembered by. */
  gap: number;
  from: number;
  /** The last folded line; undefined after the last hunk until the file has been read. */
  to?: number;
  /** After the last change: there is no change below it. */
  tail: boolean;
  section: string;
};

export type Row = LineRow | GapRow;

/** `down` goes on from the change above a gap, `up` from the one below it. */
export type UnfoldPart = "up" | "down" | "all";
export const UNFOLD_STEP = 20;

export const isGap = (row: Row): row is GapRow => "gap" in row;

/** What was unfolded of a file: its text, and how many lines of each gap show from its top and bottom. */
export type Unfolded = {
  text: readonly string[];
  gaps: ReadonlyMap<number, { top: number; bottom: number }>;
  /** The lines made from the text so far: one object per line, however often the rows are built. */
  lines: Map<number, DiffLine>;
};

export type FileRows = {
  rows: Row[];
  segments: DiffLine[][];
  /** The line a changed line is compared with word by word. */
  partner: ReadonlyMap<DiffLine, DiffLine>;
  /** The runs of changed rows, [first, last]: what "next change" steps through. */
  changes: [number, number][];
  /** The widest line in columns, for the sideways scroller. */
  columns: number;
  digits: number;
};

/** Beyond this many tries a changed block is paired line by line in its order. */
const MAX_PAIR_TRIES = 900;
const MIN_LIKENESS = 0.4;
const MAX_BLANK_CELLS = 250_000;
/** Git shows this many kept lines after a change; fewer at the end of a hunk mean the file ends there. */
const CONTEXT = 3;

const bare = (text: string) => text.replace(/\s+/g, "");

/** The hunks with every line that changed only in its blanks shown as kept, and no hunk left without a change. */
export function withoutBlankChanges(hunks: readonly Hunk[]): Hunk[] {
  return hunks.flatMap((hunk) => {
    const lines: DiffLine[] = [];
    let changed = false;
    for (let at = 0; at < hunk.lines.length;) {
      if (hunk.lines[at].kind === "context") {
        lines.push(hunk.lines[at++]);
        continue;
      }
      const block: DiffLine[] = [];
      while (at < hunk.lines.length && hunk.lines[at].kind !== "context") block.push(hunk.lines[at++]);
      const removed = block.filter((line) => line.kind === "delete");
      const added = block.filter((line) => line.kind === "add");
      const pairs = commonPairs(removed.map((line) => bare(line.text)), added.map((line) => bare(line.text)), MAX_BLANK_CELLS);
      let i = 0;
      let j = 0;
      for (const [left, right] of [...pairs, [removed.length, added.length]]) {
        // A blank line that only one side has is a change of blanks too.
        for (; i < left; i++) if (bare(removed[i].text)) { lines.push(removed[i]); changed = true; }
        for (; j < right; j++) {
          if (bare(added[j].text)) { lines.push(added[j]); changed = true; }
          else lines.push({ ...added[j], kind: "context" });
        }
        if (left < removed.length && right < added.length) {
          lines.push({ ...added[right], kind: "context", oldLine: removed[left].oldLine });
          i++;
          j++;
        }
      }
    }
    return changed ? [{ ...hunk, lines }] : [];
  });
}

/**
 * Which removed line stands beside which added one, in order. Blocks of one size are paired by position;
 * otherwise the pairs that share most words are found, so an inserted line does not shift the rest.
 */
export function pairLines(removed: readonly DiffLine[], added: readonly DiffLine[]): [number, number][] {
  const n = removed.length;
  const m = added.length;
  if (n === m || n === 0 || m === 0 || n * m > MAX_PAIR_TRIES) return Array.from({ length: Math.min(n, m) }, (_, i) => [i, i]);
  const width = m + 1;
  const alike = new Float64Array(n * m);
  const best = new Float64Array((n + 1) * width);
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      const score = likeness(removed[i].text, added[j].text);
      alike[i * m + j] = score < MIN_LIKENESS ? -1 : score;
      best[i * width + j] = Math.max(best[(i + 1) * width + j], best[i * width + j + 1], alike[i * m + j] + best[(i + 1) * width + j + 1]);
    }
  }
  const pairs: [number, number][] = [];
  for (let i = 0, j = 0; i < n && j < m;) {
    if (alike[i * m + j] >= 0 && best[i * width + j] === alike[i * m + j] + best[(i + 1) * width + j + 1]) pairs.push([i++, j++]);
    else if (best[(i + 1) * width + j] >= best[i * width + j + 1]) i++;
    else j++;
  }
  return pairs;
}

const NOTE_COLUMNS = 24;

/** A line's width in columns: a tab reaches to the next fourth, a character of a wide script takes two. */
export function columnsOf(text: string): number {
  let columns = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    columns += code === 9 ? 4 - (columns % 4) : code >= 0x1100 && (code < 0x1160 || (code >= 0x2e80 && code < 0xa4d0) || (code >= 0xac00 && code < 0xd7a4) || (code >= 0xf900 && code < 0xfb00) || (code >= 0xfe30 && code < 0xfe70) || (code >= 0xff00 && code < 0xff61)) ? 2 : 1;
  }
  return columns;
}

/** Text past this is not drawn: a minified file's line is not something to read here. */
export const MAX_DRAWN = 3_000;

export function buildRows(hunks: readonly Hunk[], mode: DiffMode, options: { unfolded?: Unfolded; canUnfold: boolean; whole?: boolean }): FileRows {
  const { unfolded, canUnfold, whole = false } = options;
  const rows: Row[] = [];
  const segments: DiffLine[][] = [];
  const partner = new Map<DiffLine, DiffLine>();
  const changes: [number, number][] = [];
  let columns = 0;
  let last = 1;

  const push = (left: DiffLine | undefined, right: DiffLine | undefined) => {
    if (segments.length === 0) segments.push([]);
    for (const line of left === right ? [left] : [left, right]) {
      if (!line) continue;
      segments[segments.length - 1].push(line);
      // The words after a line (cut short, no newline at its end) need room too.
      const clipped = line.text.length > MAX_DRAWN;
      columns = Math.max(columns, (clipped ? MAX_DRAWN : columnsOf(line.text)) + (clipped || line.noEol ? NOTE_COLUMNS : 0));
      last = Math.max(last, line.oldLine ?? 0, line.newLine ?? 0);
    }
    rows.push({ left, right, segment: segments.length - 1 });
  };
  // `shift`: how much smaller the old side's number of a kept line is here.
  const fold = (from: number, to: number | undefined, shift: number, section: string, tail: boolean) => {
    if (to !== undefined && to < from) return;
    const shown = unfolded?.gaps.get(from);
    const end = to ?? unfolded?.text.length;
    if (end !== undefined && end < from) return;
    const kept = (number: number) => {
      let line = unfolded!.lines.get(number);
      if (!line) {
        const text = unfolded!.text[number - 1] ?? "";
        line = { kind: "context", text, oldLine: number - shift, newLine: number };
        unfolded!.lines.set(number, line);
      }
      push(line, line);
    };
    const top = shown ? Math.min(shown.top, end! - from + 1) : 0;
    const bottom = shown ? Math.min(shown.bottom, end! - from + 1 - top) : 0;
    for (let number = from; number < from + top; number++) kept(number);
    if (end === undefined || from + top <= end - bottom) {
      rows.push({ gap: from, from: from + top, to: end === undefined ? undefined : end - bottom, tail, section });
      segments.push([]);
    }
    for (let number = end! - bottom + 1; number <= end!; number++) kept(number);
  };

  let next = 1;
  let shift = 0;
  hunks.forEach((hunk) => {
    fold(next, hunk.newStart - 1, shift, hunk.section, false);
    for (let at = 0; at < hunk.lines.length;) {
      const line = hunk.lines[at];
      if (line.kind === "context") {
        push(line, line);
        at++;
        continue;
      }
      const start = at;
      while (at < hunk.lines.length && hunk.lines[at].kind !== "context") at++;
      const block = hunk.lines.slice(start, at);
      const removed = block.filter((item) => item.kind === "delete");
      const added = block.filter((item) => item.kind === "add");
      const pairs = pairLines(removed, added);
      for (const [i, j] of pairs) partner.set(removed[i], added[j]).set(added[j], removed[i]);
      const first = rows.length;
      if (mode === "unified") {
        for (const item of block) push(item.kind === "delete" ? item : undefined, item.kind === "add" ? item : undefined);
      } else {
        let i = 0;
        let j = 0;
        for (const [left, right] of [...pairs, [removed.length, added.length]]) {
          while (i < left || j < right) push(i < left ? removed[i++] : undefined, j < right ? added[j++] : undefined);
          if (left < removed.length && right < added.length) push(removed[i++], added[j++]);
        }
      }
      changes.push([first, rows.length - 1]);
    }
    const end = hunk.lines[hunk.lines.length - 1];
    next = hunk.newStart + hunk.newCount;
    shift = next - (hunk.oldStart + hunk.oldCount);
    if (hunk !== hunks[hunks.length - 1] || whole || !canUnfold || end?.noEol) return;
    const trailing = hunk.lines.length - 1 - hunk.lines.findLastIndex((line) => line.kind !== "context");
    if (trailing >= CONTEXT) fold(next, undefined, shift, "", true);
  });
  return { rows, segments, partner, changes, columns, digits: Math.max(3, String(last).length) };
}

/**
 * Whether a file's text is the new side these hunks speak of. An agent may have written the file since;
 * unfolding lines from another version would show code that never stood there.
 */
export function fitsText(hunks: readonly Hunk[], text: readonly string[]): boolean {
  return hunks.every((hunk) => hunk.lines.every((line) => line.newLine === undefined || text[line.newLine - 1] === line.text));
}

export const ROW_HEIGHT = 20;
export const GAP_HEIGHT = 28;
/** Rows drawn, and put aside, together. */
export const PIECE = 60;

/** The height a stretch of rows will take, for the room held for it before it is drawn. */
export function heightOf(rows: readonly Row[], from: number, to: number, wrapAt: number | undefined): number {
  let height = 0;
  for (let i = from; i < to; i++) {
    const row = rows[i];
    if (isGap(row)) height += GAP_HEIGHT;
    else if (wrapAt === undefined) height += ROW_HEIGHT;
    else {
      const widest = Math.max(row.left ? columnsOf(row.left.text.slice(0, MAX_DRAWN)) : 0, row.right && row.right !== row.left ? columnsOf(row.right.text.slice(0, MAX_DRAWN)) : 0);
      height += ROW_HEIGHT * Math.max(1, Math.ceil(widest / wrapAt));
    }
  }
  return height;
}

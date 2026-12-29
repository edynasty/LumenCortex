/*
 * What changed inside a changed line: the words of a removed line and of the added line beside it are
 * compared, and the ones only one side has are marked.
 */
import { commonPairs } from "./common";

/** A marked part of a line's text, [start, end). */
export type Span = readonly [number, number];

// A word, one character of a script written without spaces, a run of blanks, or one other character.
const UNSPACED = "[\\p{Script=Han}\\p{Script=Hiragana}\\p{Script=Katakana}\\p{Script=Thai}]";
const TOKEN = new RegExp(`${UNSPACED}|(?:(?!${UNSPACED})[\\p{L}\\p{M}\\p{N}_])+|\\s+|[^]`, "gu");
/** Longer lines are data, not prose or code: their marks would cost more than they tell. */
const MAX_CHARS = 2_000;
const MAX_CELLS = 40_000;
/** With less than this share of its text kept, a pair is a rewrite: marks would cover both lines. */
const MIN_KEPT = 0.35;

export type WordMarks = { before: Span[]; after: Span[] };

const solid = (tokens: readonly string[]) => tokens.reduce((sum, token) => sum + (token.trim() ? token.length : 0), 0);

function spans(tokens: readonly string[], kept: ReadonlySet<number>): Span[] {
  const out: [number, number][] = [];
  let at = 0;
  tokens.forEach((token, index) => {
    const start = at;
    at += token.length;
    if (kept.has(index)) return;
    const last = out[out.length - 1];
    // Two marks with only blanks between them read as one.
    if (last && (last[1] === start || (index > 0 && last[1] === start - tokens[index - 1].length && !tokens[index - 1].trim()))) last[1] = at;
    else out.push([start, at]);
  });
  return out;
}

/** The marks of both lines, or null where marking would say nothing: equal, rewritten or endless lines. */
export function wordMarks(before: string, after: string): WordMarks | null {
  if (before === after || !before.trim() || !after.trim() || before.length > MAX_CHARS || after.length > MAX_CHARS) return null;
  const a = before.match(TOKEN) ?? [];
  const b = after.match(TOKEN) ?? [];
  const pairs = commonPairs(a, b, MAX_CELLS);
  if (solid(pairs.map(([index]) => a[index])) < MIN_KEPT * Math.max(solid(a), solid(b))) return null;
  return {
    before: spans(a, new Set(pairs.map(([index]) => index))),
    after: spans(b, new Set(pairs.map(([, index]) => index))),
  };
}

/** How alike two lines are, 0 to 1, from the words they share; cheap enough to try many pairs. */
export function likeness(before: string, after: string): number {
  if (before === after) return 1;
  const words = (text: string) => text.slice(0, MAX_CHARS).match(/[\p{L}\p{N}_]+/gu) ?? [];
  const a = words(before);
  const b = words(after);
  if (a.length === 0 || b.length === 0) return 0;
  const left = new Map<string, number>();
  for (const word of a) left.set(word, (left.get(word) ?? 0) + word.length);
  let shared = 0;
  for (const word of b) {
    const have = left.get(word) ?? 0;
    if (have <= 0) continue;
    shared += word.length;
    left.set(word, have - word.length);
  }
  return shared / Math.max(solid(a), solid(b));
}

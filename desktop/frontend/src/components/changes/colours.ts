/*
 * Syntax colours for the lines of a diff, asked for by what is on screen. Rows are drawn at once in plain
 * text; a run of lines is tokenized from its top down to the last row shown, as the two texts it holds:
 * the old side (kept and removed lines) and the new one, so a comment over several lines keeps its colour.
 */
import { MAX_HIGHLIGHT_LINES, canHighlight, progressiveHighlight, type HighlightToken, type ProgressiveHighlight } from "../../lib/highlight";
import type { DiffLine } from "./patch";

const colours = new WeakMap<DiffLine, HighlightToken[]>();

export const coloursOf = (line: DiffLine) => colours.get(line);

type Text = { lines: DiffLine[]; tokens: ProgressiveHighlight; applied: number };
type Run = { old: Text; next: Text; at: Map<DiffLine, number> };
const runs = new WeakMap<readonly DiffLine[], Run>();

function runOf(segment: readonly DiffLine[], language: string): Run {
  let run = runs.get(segment);
  if (!run) {
    const text = (lines: DiffLine[]): Text => ({ lines, tokens: progressiveHighlight(lines.map((line) => line.text), language), applied: 0 });
    const at = new Map<DiffLine, number>();
    const old: DiffLine[] = [];
    const next: DiffLine[] = [];
    for (const line of segment) {
      // A kept line is in both texts and takes the new one's colours.
      if (line.kind !== "add") {
        if (line.kind === "delete") at.set(line, old.length);
        old.push(line);
      }
      if (line.kind !== "delete") {
        at.set(line, next.length);
        next.push(line);
      }
    }
    run = { old: text(old), next: text(next), at };
    runs.set(segment, run);
  }
  return run;
}

async function paintText(text: Text, until: number, wanted: () => boolean, removedOnly: boolean): Promise<void> {
  await text.tokens.upTo(until, wanted);
  for (; text.applied < Math.min(text.tokens.lines.length, text.lines.length); text.applied++) {
    const line = text.lines[text.applied];
    if (!removedOnly || line.kind === "delete") colours.set(line, text.tokens.lines[text.applied]);
  }
}

/** Colours these lines of a segment while they are `wanted`; true when one of them got its colours. */
export async function paint(segment: readonly DiffLine[], lines: readonly DiffLine[], language: string, wanted: () => boolean): Promise<boolean> {
  const missing = lines.filter((line) => !colours.has(line));
  if (missing.length === 0 || !canHighlight(language) || segment.length > MAX_HIGHLIGHT_LINES) return false;
  const run = runOf(segment, language);
  let old = -1;
  let next = -1;
  for (const line of missing) {
    if (line.kind === "delete") old = Math.max(old, run.at.get(line) ?? -1);
    else next = Math.max(next, run.at.get(line) ?? -1);
  }
  try {
    if (next >= 0) await paintText(run.next, next, wanted, false);
    if (old >= 0) await paintText(run.old, old, wanted, true);
  } catch {
    // A grammar that does not load or run leaves the code plain.
    return false;
  }
  return missing.some((line) => colours.has(line));
}

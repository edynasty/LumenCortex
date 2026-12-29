/*
 * One changed file as the view needs it: its hunks and rows, made when it is first looked at and kept as
 * long as the file's change is the same.
 */
import type { DiffScope } from "../review/useReviewState";
import type { ChangedFile, ChangesSource } from "./changes-loader";
import { newFileHunks, parseHunks, type Hunk } from "./patch";
import { UNFOLD_STEP, buildRows, fitsText, isGap, withoutBlankChanges, type DiffMode, type FileRows, type GapRow, type UnfoldPart, type Unfolded } from "./rows";

const hunks = new WeakMap<ChangedFile, Hunk[]>();
const blanked = new WeakMap<ChangedFile, Hunk[]>();
const unfolded = new WeakMap<ChangedFile, Unfolded>();
const built = new WeakMap<ChangedFile, { key: string; unfolded?: Unfolded; rows: FileRows }>();

export function hunksOf(file: ChangedFile): Hunk[] {
  let known = hunks.get(file);
  if (!known) {
    known = file.untracked ? newFileHunks(file.text) : parseHunks(file.text);
    hunks.set(file, known);
  }
  return known;
}

export const unfoldedOf = (file: ChangedFile) => unfolded.get(file);

export const isDeleted = (file: ChangedFile) => file.worktree === "D" || file.index === "D";

/** Where to look at the file on disk: its first changed line, or the one after lines that were removed. */
export function firstChangedLine(file: ChangedFile): number | undefined {
  const hunk = file.state === "text" ? hunksOf(file).at(0) : undefined;
  if (!hunk) return undefined;
  const at = hunk.lines.findIndex((line) => line.kind !== "context");
  return hunk.lines.slice(at).find((line) => line.newLine !== undefined)?.newLine ?? hunk.newStart;
}

/** The letter a file is shown with: what Git says of it in this scope, "A" for one it does not track yet. */
export function letterOf(file: Pick<ChangedFile, "index" | "worktree" | "oldPath" | "untracked">, scope: DiffScope): string {
  if (file.untracked) return "A";
  if (file.oldPath) return "R";
  return scope === "staged" ? file.index : file.worktree;
}

/** Whether the file on disk is the new side of the change, so its folded lines can be read from it. */
export const canUnfold = (file: ChangedFile, scope: DiffScope) => !isDeleted(file) && !file.untracked && (scope === "worktree" || file.worktree === " ");

export function rowsOf(file: ChangedFile, scope: DiffScope, mode: DiffMode, ignoreBlanks: boolean): FileRows {
  const key = `${scope} ${mode} ${ignoreBlanks}`;
  const shown = unfolded.get(file);
  const known = built.get(file);
  if (known?.key === key && known.unfolded === shown) return known.rows;
  let source = hunksOf(file);
  if (ignoreBlanks && !file.untracked) {
    source = blanked.get(file) ?? withoutBlankChanges(source);
    blanked.set(file, source);
  }
  const rows = buildRows(source, mode, { unfolded: shown, canUnfold: canUnfold(file, scope), whole: file.untracked || isDeleted(file) });
  built.set(file, { key, unfolded: shown, rows });
  return rows;
}

/** Shows more of a gap. Answers why not, when the file cannot be read or is not the one compared any more. */
export async function unfold(file: ChangedFile, gap: GapRow, part: UnfoldPart, readFile: ChangesSource["readFile"]): Promise<"unreadable" | "stale" | undefined> {
  let shown = unfolded.get(file);
  if (!shown) {
    const answer = await readFile(file.path).catch(() => undefined);
    if (!answer?.file || answer.file.binary) return "unreadable";
    const text = answer.file.content.split("\n").map((line) => (line.endsWith("\r") ? line.slice(0, -1) : line));
    if (text[text.length - 1] === "") text.pop();
    if (!fitsText(hunksOf(file), text)) return "stale";
    shown = unfolded.get(file) ?? { text, gaps: new Map(), lines: new Map() };
  }
  const now = shown.gaps.get(gap.gap) ?? { top: 0, bottom: 0 };
  const next = part === "all" ? { top: Infinity, bottom: 0 }
    : part === "down" ? { ...now, top: now.top + UNFOLD_STEP }
      : { ...now, bottom: now.bottom + UNFOLD_STEP };
  unfolded.set(file, { ...shown, gaps: new Map(shown.gaps).set(gap.gap, next) });
  return undefined;
}

/** The row that shows a line of the new side, or the nearest one after it. */
export function rowAtLine(rows: FileRows, line: number): number {
  const at = rows.rows.findIndex((row) => (isGap(row) ? row.to === undefined || row.to >= line : (row.right?.newLine ?? 0) >= line));
  return at < 0 ? rows.rows.length - 1 : at;
}

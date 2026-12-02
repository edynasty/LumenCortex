export type DiffLineKind = "meta" | "context" | "add" | "delete";

export type DiffLine = {
  kind: DiffLineKind;
  text: string;
  oldLine?: number;
  newLine?: number;
};

export type SplitRow = {
  left?: DiffLine;
  right?: DiffLine;
};

/**
 * Parses one file's unified diff into rows. The file header before the first hunk (`diff --git`,
 * `index`, `---`/`+++`, mode lines) is dropped: the diff head bar already names the file. Hunk
 * headers and in-hunk notes such as "\ No newline at end of file" stay as meta rows.
 */
export function parseUnifiedDiff(content: string): DiffLine[] {
  const lines = content.replace(/\r\n/g, "\n").split("\n");
  const out: DiffLine[] = [];
  let oldLine = 0;
  let newLine = 0;
  let inHunk = false;

  for (const text of lines) {
    const hunk = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(text);
    if (hunk) {
      oldLine = Number(hunk[1]);
      newLine = Number(hunk[2]);
      inHunk = true;
      out.push({ kind: "meta", text });
      continue;
    }
    if (/^diff --git /.test(text)) {
      inHunk = false;
      continue;
    }
    // Outside a hunk every line is file header; inside one, the first column alone decides,
    // so a removed line that itself starts with "--" is still a deletion.
    if (!inHunk) continue;
    if (text.startsWith("+")) {
      out.push({ kind: "add", text: text.slice(1), newLine });
      newLine++;
      continue;
    }
    if (text.startsWith("-")) {
      out.push({ kind: "delete", text: text.slice(1), oldLine });
      oldLine++;
      continue;
    }
    if (text.startsWith(" ")) {
      out.push({ kind: "context", text: text.slice(1), oldLine, newLine });
      oldLine++;
      newLine++;
      continue;
    }
    if (text.startsWith("\\")) out.push({ kind: "meta", text });
  }
  return out;
}

export function splitDiffRows(lines: DiffLine[]): SplitRow[] {
  const rows: SplitRow[] = [];
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.kind === "delete") {
      const next = lines[i + 1];
      if (next?.kind === "add") {
        rows.push({ left: line, right: next });
        i++;
      } else {
        rows.push({ left: line });
      }
    } else if (line.kind === "add") {
      rows.push({ right: line });
    } else {
      rows.push({ left: line, right: line });
    }
  }
  return rows;
}

export function diffStats(lines: DiffLine[]) {
  return lines.reduce(
    (stats, line) => {
      if (line.kind === "add") stats.additions++;
      if (line.kind === "delete") stats.deletions++;
      return stats;
    },
    { additions: 0, deletions: 0 }
  );
}

/** The changed span of a line, [start, end) in its text. */
export type WordSpan = readonly [number, number];

const WORD = /[\p{L}\p{N}_]/u;
/** Below this share of common text the pair reads as a rewrite: nothing is marked inside it. */
const MIN_COMMON = 0.3;

/**
 * The words that changed inside a single-line edit: one deleted line directly followed by one added line
 * (the pair the split view shows side by side), marked from the first differing word to the last. A
 * longer run of changes, an empty side, or a line rewritten more than it was kept marks nothing; the
 * line's own background already says it changed.
 */
export function wordChanges(lines: readonly DiffLine[]): Map<DiffLine, WordSpan> {
  const spans = new Map<DiffLine, WordSpan>();
  for (let i = 1; i < lines.length; i++) {
    const before = lines[i - 1];
    const after = lines[i];
    if (before.kind !== "delete" || after.kind !== "add") continue;
    if (lines[i - 2]?.kind === "delete" || lines[i + 1]?.kind === "add") continue;
    const pair = changedSpans(before.text, after.text);
    if (!pair) continue;
    spans.set(before, pair[0]);
    spans.set(after, pair[1]);
  }
  return spans;
}

function changedSpans(a: string, b: string): [WordSpan, WordSpan] | null {
  if (!a || !b || a === b) return null;
  const max = Math.min(a.length, b.length);
  let prefix = 0;
  while (prefix < max && a[prefix] === b[prefix]) prefix++;
  let suffix = 0;
  while (suffix < max - prefix && a[a.length - 1 - suffix] === b[b.length - 1 - suffix]) suffix++;
  // Whole words: a change that starts or ends inside a word marks that word.
  while (prefix > 0 && WORD.test(a[prefix - 1]) && (WORD.test(a[prefix] ?? "") || WORD.test(b[prefix] ?? ""))) prefix--;
  while (suffix > 0 && WORD.test(a[a.length - suffix]) && (WORD.test(a[a.length - suffix - 1] ?? "") || WORD.test(b[b.length - suffix - 1] ?? ""))) suffix--;
  if (prefix + suffix < MIN_COMMON * Math.max(a.length, b.length)) return null;
  return [[prefix, a.length - suffix], [prefix, b.length - suffix]];
}

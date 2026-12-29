/*
 * Git's unified diff, read in two steps: `splitPatch` cuts a patch into its files and counts them (cheap,
 * once per read), `parseHunks` turns one file's text into lines (only for a file that comes into view).
 */

export type DiffLineKind = "context" | "add" | "delete";

export type DiffLine = {
  kind: DiffLineKind;
  /** The line without its sign and its line ending. */
  text: string;
  oldLine?: number;
  newLine?: number;
  /** The line ends in CR LF. */
  cr?: true;
  /** The file ends here without a line break. */
  noEol?: true;
};

export type Hunk = {
  /** The first line the hunk covers on each side; with no lines there, the one that would follow. */
  oldStart: number;
  newStart: number;
  oldCount: number;
  newCount: number;
  /** The function or section Git named after the hunk's header. */
  section: string;
  lines: DiffLine[];
};

export type PatchFile = {
  path: string;
  /** The path before a rename or copy. */
  oldPath?: string;
  kind: "modified" | "added" | "deleted" | "renamed" | "copied";
  binary: boolean;
  /** A change of the file's mode, as Git writes it ("100644"). */
  mode?: { from: string; to: string };
  added: number;
  removed: number;
  /** The file's part of the patch, header and all: equal text is an equal change. */
  text: string;
};

const FILE_START = /^diff --(?:git|cc|combined) /;
const HUNK = /^(@{2,})((?: -\d+(?:,\d+)?)+) \+(\d+)(?:,(\d+))? \1(.*)$/;

/** A path as a patch header writes it: quoted, with octal bytes, when it is not plain ASCII. */
function unquote(raw: string): string {
  if (!raw.startsWith("\"")) return raw;
  const bytes: number[] = [];
  const encoder = new TextEncoder();
  const escapes: Record<string, number> = { a: 7, b: 8, t: 9, n: 10, v: 11, f: 12, r: 13 };
  for (let i = 1; i < raw.length && raw[i] !== "\""; i++) {
    if (raw[i] !== "\\") {
      const char = String.fromCodePoint(raw.codePointAt(i)!);
      bytes.push(...encoder.encode(char));
      i += char.length - 1;
      continue;
    }
    const octal = /^[0-3][0-7]{2}/.exec(raw.slice(i + 1, i + 4));
    if (octal) {
      bytes.push(parseInt(octal[0], 8));
      i += 3;
    } else {
      i += 1;
      bytes.push(escapes[raw[i]] ?? raw.charCodeAt(i));
    }
  }
  return new TextDecoder().decode(new Uint8Array(bytes));
}

/** The path of a `---` / `+++` line; Git ends a path that holds a space with a tab. */
function sidePath(raw: string): string | undefined {
  const path = unquote(raw.startsWith("\"") ? raw : raw.replace(/\t.*$/, ""));
  return path === "/dev/null" ? undefined : path.replace(/^[a-z]\//, "");
}

/** The path of a `diff --git a/x b/x` line whose two sides are the same path (a rename names both itself). */
function headerPath(line: string): string {
  const rest = line.replace(FILE_START, "");
  if (!line.startsWith("diff --git ")) return unquote(rest);
  if (rest.endsWith("\"")) {
    const at = rest.lastIndexOf(" \"");
    return unquote(at < 0 ? rest : rest.slice(at + 1)).replace(/^[a-z]\//, "");
  }
  return rest.slice((rest.length + 1) / 2).replace(/^[a-z]\//, "");
}

function readFile(text: string): PatchFile {
  const file: PatchFile = { path: "", kind: "modified", binary: false, added: 0, removed: 0, text };
  let from: string | undefined;
  let to: string | undefined;
  let modeFrom = "";
  let parents = 0;
  for (let at = 0; at < text.length;) {
    let end = text.indexOf("\n", at);
    if (end < 0) end = text.length;
    const first = text.charCodeAt(at);
    if (parents > 0 && first !== 64 /* @ */) {
      // One sign column per parent: any "+" adds, any "-" removes.
      for (let column = 0; column < parents; column++) {
        const sign = text.charCodeAt(at + column);
        if (sign === 43) { file.added++; break; }
        if (sign === 45) { file.removed++; break; }
        if (sign !== 32) break;
      }
      at = end + 1;
      continue;
    }
    const line = text.slice(at, end).replace(/\r$/, "");
    at = end + 1;
    const hunk = HUNK.exec(line);
    if (hunk) parents = hunk[1].length - 1;
    else if (parents > 0) continue;
    else if (FILE_START.test(line)) file.path = headerPath(line);
    else if (line.startsWith("--- ")) from = sidePath(line.slice(4));
    else if (line.startsWith("+++ ")) to = sidePath(line.slice(4));
    else if (line.startsWith("new file mode ")) file.kind = "added";
    else if (line.startsWith("deleted file mode ")) file.kind = "deleted";
    else if (line.startsWith("old mode ")) modeFrom = line.slice(9);
    else if (line.startsWith("new mode ")) file.mode = { from: modeFrom, to: line.slice(9) };
    else if (/^(rename|copy) from /.test(line)) file.oldPath = unquote(line.replace(/^\w+ from /, ""));
    else if (/^(rename|copy) to /.test(line)) {
      file.kind = line.startsWith("rename") ? "renamed" : "copied";
      to = unquote(line.replace(/^\w+ to /, ""));
    } else if (/^Binary files .* differ$/.test(line) || line === "GIT binary patch") file.binary = true;
  }
  file.path = to ?? from ?? file.path;
  return file;
}

/** The files of a patch, in its order. Text without a file header (bare hunks) is one file with no path. */
export function splitPatch(content: string): PatchFile[] {
  const files: PatchFile[] = [];
  let start = 0;
  // Only a file header starts a line with "d": inside a hunk the first column is the line's sign.
  for (let at = content.indexOf("\ndiff --"); at >= 0; at = content.indexOf("\ndiff --", at + 1)) {
    if (!FILE_START.test(content.slice(at + 1, at + 20))) continue;
    if (content.slice(start, at).trim()) files.push(readFile(content.slice(start, at + 1)));
    start = at + 1;
  }
  if (content.slice(start).trim()) files.push(readFile(content.slice(start)));
  return files;
}

/** One file's hunks. A combined diff's old numbers are those of its first parent. */
export function parseHunks(text: string): Hunk[] {
  const hunks: Hunk[] = [];
  let hunk: Hunk | undefined;
  let parents = 1;
  let oldLine = 0;
  let newLine = 0;
  let oldLeft = 0;
  let newLeft = 0;
  const rows = text.split("\n");
  // What follows the patch's own last line break is not a line of the file.
  if (rows[rows.length - 1] === "") rows.pop();
  for (const raw of rows) {
    const head = raw.startsWith("@@") ? HUNK.exec(raw.replace(/\r$/, "")) : null;
    if (head) {
      const [oldStart, oldCount = "1"] = head[2].trim().split(" ")[0].slice(1).split(",");
      parents = head[1].length - 1;
      oldLeft = Number(oldCount);
      newLeft = Number(head[4] ?? "1");
      // With no lines on a side, Git names the line before the change.
      oldLine = Number(oldStart) + (oldLeft === 0 ? 1 : 0);
      newLine = Number(head[3]) + (newLeft === 0 ? 1 : 0);
      hunk = { oldStart: oldLine, newStart: newLine, oldCount: 0, newCount: 0, section: head[5].trim(), lines: [] };
      hunks.push(hunk);
      continue;
    }
    if (!hunk) continue;
    if (raw.startsWith("\\")) {
      const last = hunk.lines[hunk.lines.length - 1];
      if (last) last.noEol = true;
      continue;
    }
    // A mail client or an editor may have cut the one space of an empty kept line.
    const signs = raw === "" && oldLeft > 0 && newLeft > 0 ? " ".repeat(parents) : raw.slice(0, parents);
    if (!/^[ +-]+$/.test(signs)) continue;
    const cr = raw.endsWith("\r");
    const line: DiffLine = { kind: "context", text: raw.slice(parents, cr ? -1 : undefined) };
    if (cr) line.cr = true;
    if (signs.includes("+")) {
      line.kind = "add";
      line.newLine = newLine++;
      newLeft--;
    } else if (signs.includes("-")) {
      line.kind = "delete";
      line.oldLine = oldLine++;
      oldLeft--;
    } else {
      line.oldLine = oldLine++;
      line.newLine = newLine++;
      oldLeft--;
      newLeft--;
    }
    if (line.oldLine !== undefined) hunk.oldCount++;
    if (line.newLine !== undefined) hunk.newCount++;
    hunk.lines.push(line);
  }
  return hunks;
}

/** A file Git does not track yet, as the change it is: every line added. */
export function newFileHunks(content: string): Hunk[] {
  if (content === "") return [];
  const rows = content.split("\n");
  const ends = rows[rows.length - 1] === "";
  if (ends) rows.pop();
  const lines = rows.map((raw, index): DiffLine => {
    const cr = raw.endsWith("\r");
    return { kind: "add", text: cr ? raw.slice(0, -1) : raw, newLine: index + 1, ...(cr && { cr: true as const }) };
  });
  if (!ends) lines[lines.length - 1].noEol = true;
  return [{ oldStart: 1, newStart: 1, oldCount: 0, newCount: lines.length, section: "", lines }];
}

/*
 * Markdown that is still being written. Two pure parts: `healMarkdown` finishes or holds back syntax the
 * text ends in the middle of, so a fence, a link, emphasis or a table never shows as raw marks; and
 * `growBlocks` keeps the blocks that can no longer change apart from the last ones, so only those are
 * parsed again as the text grows.
 */
import { Marked, type Token } from "marked";

// A private instance: an extension another package registers on the global `marked` cannot change it.
const parser = new Marked({ gfm: true, breaks: false, pedantic: false, async: false });

// CommonMark reads no emphasis in "**注意：**这里", since it wants a space after the punctuation. Text
// without spaces never has one, and nobody who writes that means the asterisks.
parser.use({
  extensions: [{
    name: "strong",
    level: "inline",
    start: (src: string) => { const at = src.indexOf("**"); return at < 0 ? undefined : at; },
    tokenizer(src: string) {
      const match = /^\*\*(?![\s*])([^*\n]+)\*\*(?!\*)/.exec(src);
      if (!match || /\s$/.test(match[1])) return undefined;
      return { type: "strong", raw: match[0], text: match[1], tokens: this.lexer.inlineTokens(match[1]) };
    },
  }],
});

export function lexMarkdown(text: string): Token[] {
  return parser.lexer(text.replace(/\r\n?/g, "\n"));
}

/** The blocks a reader sees: blank lines and link definitions draw nothing. */
export function visibleBlocks(tokens: Token[]): Token[] {
  return tokens.filter((token) => token.type !== "space" && token.type !== "def");
}

// —— Unfinished syntax ——

const FENCE = /^(?:\s*(?:[-*+]|\d{1,9}[.)])\s+)*\s*(`{3,}|~{3,})(.*)$/;
/** A line that so far is only the mark of a block: a bullet, a number, a heading, a rule, a fence. */
const BARE_MARK = /^\s*(?:>\s*)*(?:(?:[-*+]|\d{1,9}[.)])\s+)*(?:#{1,6}|[-*+]|\d{1,9}[.)]?|[-*_]{2,}|=+|\||`{1,2}|~{1,2}|\[[ xX]?\]?)?\s*$/;
const DELIMITER_ROW = /^\s*\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?\s*$/;
const BLOCK_START = /^\s*(?:>\s*)*(?:(?:[-*+]|\d{1,9}[.)])\s+(?:\[[ xX]\]\s+)?|#{1,6}\s+|>\s*)*/;

/** `text` as it reads if it ended here: unfinished syntax is closed, or left out until it says something. */
export function healMarkdown(text: string): string {
  const fence = openFence(text);
  if (fence) {
    if (fence.bodyAt === undefined) return text.slice(0, fence.at);
    const last = text.lastIndexOf("\n") + 1;
    // The fence that closes it is being typed: it is not a line of the code.
    const closing = last >= fence.bodyAt && text.slice(last).trim();
    return closing && [...closing].every((char) => char === fence.char) ? text.slice(0, last - 1) : text;
  }
  const last = text.lastIndexOf("\n") + 1;
  let kept = text;
  if (last < text.length && BARE_MARK.test(text.slice(last))) kept = text.slice(0, last);

  const chunkAt = kept.lastIndexOf("\n\n", kept.trimEnd().length) + 1;
  const table = tableStart(kept.slice(chunkAt).replace(/^\n+/, ""));
  if (table === "unfinished") return kept.slice(0, chunkAt);

  const body = kept.trimEnd();
  const lineAt = Math.max(chunkAt, body.lastIndexOf("\n") + 1);
  let from = chunkAt;
  // Emphasis may run over a soft line break, but not into another item, heading or cell.
  for (let at = lineAt; at >= chunkAt; at = at > chunkAt ? Math.max(chunkAt, body.lastIndexOf("\n", at - 2) + 1) : -1) {
    const mark = BLOCK_START.exec(body.slice(at))?.[0].length ?? 0;
    if (mark > 0 || at === chunkAt) { from = at + mark; break; }
  }
  if (table === "table") from = Math.max(lineAt, body.lastIndexOf("|") + 1);
  return kept.slice(0, from) + healInline(kept.slice(from));
}

function openFence(text: string): { at: number; char: string; bodyAt?: number } | undefined {
  let open: { at: number; char: string; size: number; bodyAt?: number } | undefined;
  for (let at = 0; at <= text.length;) {
    const end = text.indexOf("\n", at);
    const line = text.slice(at, end < 0 ? undefined : end);
    const match = FENCE.exec(line);
    if (open) {
      if (match && match[1][0] === open.char && match[1].length >= open.size && !match[2].trim()) open = undefined;
    } else if (match && !(match[1][0] === "`" && match[2].includes("`"))) {
      open = { at, char: match[1][0], size: match[1].length, bodyAt: end < 0 ? undefined : end + 1 };
    }
    if (end < 0) break;
    at = end + 1;
  }
  return open;
}

/** Whether the lines are a table, or may become one once the row under its header is written. */
function tableStart(chunk: string): "table" | "unfinished" | undefined {
  if (!/^\s*\|/.test(chunk)) return undefined;
  const [, second, ...rest] = chunk.split("\n");
  if (second === undefined) return "unfinished";
  if (DELIMITER_ROW.test(second) && rest.length > 0) return "table";
  return rest.length === 0 && /^[\s|:-]*$/.test(second) ? "unfinished" : undefined;
}

type Mark = { mark: string; at: number };

function healInline(source: string): string {
  let text = source;
  const open: Mark[] = [];
  for (let i = 0; i < text.length;) {
    const char = text[i];
    if (char === "\\") {
      if (i === text.length - 1) return close(text.slice(0, i), open);
      i += 2;
    } else if (char === "`") {
      const size = runLength(text, i);
      const end = closingTicks(text, i + size, size);
      if (end < 0) {
        const code = text.slice(i + size).replace(/`+$/, "");
        if (!code.trim()) return close(text.slice(0, i), open);
        const ticks = "`".repeat(size);
        return close(text.slice(0, i) + ticks + code + ticks, open);
      }
      i = end;
    } else if (char === "[") {
      const image = text[i - 1] === "!";
      const label = matching(text, i, "[", "]");
      if (label > 0 && label < text.length - 1 && text[label + 1] !== "(") { i += 1; continue; }
      const target = label > 0 && text[label + 1] === "(" ? matching(text, label + 1, "(", ")") : -1;
      if (target > 0) { i = target + 1; continue; }
      if (label > 0 && text.slice(label).includes("\n")) { i += 1; continue; }
      if (image) return close(text.slice(0, i - 1), open);
      // Its words are shown as words until the link has somewhere to go.
      if (label > 0) text = text.slice(0, i) + text.slice(i + 1, label);
      else text = text.slice(0, i) + text.slice(i + 1);
    } else if (char === "<" && /^<(?:[a-zA-Z/!][^>\n]{0,200})?$/.test(text.slice(i))) {
      return close(text.slice(0, i), open);
    } else if (char === "*" || char === "_" || char === "~") {
      const size = runLength(text, i);
      if (i + size >= text.trimEnd().length) return close(text.slice(0, i), open);
      emphasis(text, i, size, open);
      i += size;
    } else i += 1;
  }
  return close(text, open);
}

function runLength(text: string, at: number): number {
  let end = at;
  while (text[end] === text[at]) end += 1;
  return end - at;
}

function closingTicks(text: string, from: number, size: number): number {
  for (let i = text.indexOf("`", from); i >= 0; i = text.indexOf("`", i)) {
    const run = runLength(text, i);
    if (run === size) return i + run;
    i += run;
  }
  return -1;
}

function matching(text: string, at: number, opening: string, closing: string): number {
  let depth = 0;
  for (let i = at; i < text.length; i += 1) {
    if (text[i] === "\\") i += 1;
    else if (text[i] === opening) depth += 1;
    else if (text[i] === closing && (depth -= 1) === 0) return i;
  }
  return -1;
}

/** Follows a run of emphasis marks: it closes what is open, and opens what is left of it. */
function emphasis(text: string, at: number, size: number, open: Mark[]) {
  const char = text[at];
  const before = text[at - 1] ?? " ";
  const after = text[at + size] ?? " ";
  const word = /[\p{L}\p{N}]/u;
  let left = size;
  if (!/\s/.test(before) && !(char === "_" && word.test(after))) {
    for (let top = open.length - 1; top >= 0 && left > 0; top -= 1) {
      const mark = open[top].mark;
      if (mark[0] !== char || mark.length > left) continue;
      left -= mark.length;
      open.length = top;
    }
  }
  if (left === 0 || /\s/.test(after) || (char === "_" && word.test(before))) return;
  if (char === "~") {
    if (left === 2) open.push({ mark: "~~", at });
    return;
  }
  const from = at + size - left;
  if (left >= 2) open.push({ mark: char.repeat(2), at: from });
  if (left % 2 === 1) open.push({ mark: char, at: from + left - 1 });
}

function close(text: string, open: Mark[]): string {
  let body = text.trimEnd();
  const space = text.slice(body.length);
  for (let top = open.length - 1; top >= 0; top -= 1) {
    const { mark, at } = open[top];
    // Nothing has been written inside it yet.
    if (body.length <= at + mark.length) body = body.slice(0, at).trimEnd();
    else body += mark;
  }
  return body + space;
}

// —— Blocks ——

export type GrowingBlocks = {
  /** Up to here the text is in `closed`. */
  end: number;
  prefix: string;
  /** Blocks that no later text can change. */
  closed: readonly Token[];
  /** The rest, parsed anew on every growth. */
  tail: readonly Token[];
};

export const NO_BLOCKS: GrowingBlocks = { end: 0, prefix: "", closed: [], tail: [] };

export function growBlocks(previous: GrowingBlocks, text: string): GrowingBlocks {
  const base = text.startsWith(previous.prefix) ? previous : NO_BLOCKS;
  const rest = text.slice(base.end);
  const tokens = lexMarkdown(healMarkdown(rest));
  // A block can close only if some non-space token follows it. Locate that boundary
  // once instead of copying a fresh token suffix for every potentially closed block.
  let lastNonSpace = tokens.length - 1;
  while (lastNonSpace >= 0 && tokens[lastNonSpace].type === "space") lastNonSpace -= 1;
  let at = 0;
  let closedCount = 0;
  let closedAt = 0;
  for (let index = 0; index < lastNonSpace; index += 1) {
    const token = tokens[index];
    const end = sourceEnd(rest, at, token.raw);
    if (end < 0) break;
    at = end;
    if (token.type === "space" || !separate(token, tokens[index + 1])) continue;
    closedCount = index + 1;
    closedAt = at;
  }
  if (!closedCount) return { ...base, tail: visibleBlocks(tokens) };
  return {
    end: base.end + closedAt,
    prefix: text.slice(0, base.end + closedAt),
    closed: [...base.closed, ...visibleBlocks(tokens.slice(0, closedCount))],
    tail: visibleBlocks(tokens.slice(closedCount)),
  };
}

/** Where `raw` ends in the text it was read from at `at`, or -1. The lexer turns a line's leading tabs into spaces. */
function sourceEnd(text: string, at: number, raw: string): number {
  if (text.startsWith(raw, at)) return at + raw.length;
  let end = at;
  for (let i = 0; i < raw.length; end += 1) {
    if (raw[i] === text[end]) i += 1;
    else if (text[end] === "\t" && raw.startsWith("    ", i)) i += 4;
    else return -1;
  }
  return end;
}

/** A blank line ends any block; a heading, a rule and a fenced block end themselves. */
function separate(token: Token, next: Token): boolean {
  if (token.type === "heading" || token.type === "hr") return true;
  if (token.type === "code" && token.codeBlockStyle !== "indented") return true;
  return next.type === "space" || token.raw.endsWith("\n\n");
}

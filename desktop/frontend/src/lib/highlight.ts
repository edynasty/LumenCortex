/*
 * Code highlighting for the Agents and review surfaces (DT-03b, IDE_COMPONENT_REUSE_PLAN.md §2.1):
 * Shiki's core with its JavaScript engine over pre-compiled grammars (no WASM, no worker, no Monaco, no
 * regex compiling at run time), VS Code's Light+ and Dark+ themes, and one lazily loaded grammar per
 * language. Everything Shiki is reached through dynamic import(), so a surface that shows no code loads
 * none of it. Long code is tokenized in slices that carry the grammar state and yield in between, so a
 * big block never holds the main thread for long. Until the grammar is ready, or when the code is too
 * large or the language unknown, the caller shows the code plain.
 *
 * The grammars use the RegExp `v` flag (WebKit 17: Safari 17, shipped with macOS 14 and offered to 12-13);
 * where it is missing a grammar fails to load and its code stays plain.
 */
import type { GrammarState, HighlighterCore, LanguageRegistration, ThemedTokenWithVariants } from "@shikijs/core";
import { CONTRAST_REPLACEMENTS } from "./highlight-colours";

/** One token in both themes; a colour is omitted where it is the theme's own text colour. */
export type HighlightToken = { content: string; light?: string; dark?: string; italic?: boolean; bold?: boolean };
export type HighlightedLines = HighlightToken[][];

type Grammar = () => Promise<{ default: LanguageRegistration[] }>;

const GRAMMARS: Record<string, Grammar> = {
  typescript: () => import("@shikijs/langs-precompiled/typescript"),
  tsx: () => import("@shikijs/langs-precompiled/tsx"),
  javascript: () => import("@shikijs/langs-precompiled/javascript"),
  jsx: () => import("@shikijs/langs-precompiled/jsx"),
  json: () => import("@shikijs/langs-precompiled/json"),
  go: () => import("@shikijs/langs-precompiled/go"),
  python: () => import("@shikijs/langs-precompiled/python"),
  rust: () => import("@shikijs/langs-precompiled/rust"),
  shellscript: () => import("@shikijs/langs-precompiled/shellscript"),
  yaml: () => import("@shikijs/langs-precompiled/yaml"),
  toml: () => import("@shikijs/langs-precompiled/toml"),
  markdown: () => import("@shikijs/langs-precompiled/markdown"),
  css: () => import("@shikijs/langs-precompiled/css"),
  scss: () => import("@shikijs/langs-precompiled/scss"),
  html: () => import("@shikijs/langs-precompiled/html"),
  xml: () => import("@shikijs/langs-precompiled/xml"),
  sql: () => import("@shikijs/langs-precompiled/sql"),
  diff: () => import("@shikijs/langs-precompiled/diff"),
  java: () => import("@shikijs/langs-precompiled/java"),
  kotlin: () => import("@shikijs/langs-precompiled/kotlin"),
  swift: () => import("@shikijs/langs-precompiled/swift"),
  // No C++ or Ruby: their grammars' first use held the main thread ~590 ms and ~130 ms in Chromium
  // (DT-03b gate); their code is plain.
  c: () => import("@shikijs/langs-precompiled/c"),
  php: () => import("@shikijs/langs-precompiled/php"),
  dockerfile: () => import("@shikijs/langs-precompiled/dockerfile"),
  ini: () => import("@shikijs/langs-precompiled/ini"),
};

const LIGHT = "light-plus";
const DARK = "dark-plus";

/** Beyond these the code is shown plain: highlighting would cost more than it reads. */
export const MAX_HIGHLIGHT_CHARS = 200_000;
export const MAX_HIGHLIGHT_LINES = 5_000;
const MAX_LINE_LENGTH = 1_000;
/** Lines tokenized per slice: well under 50 ms in Chromium for typical code in both themes. */
export const SLICE_LINES = 100;
const CACHE_ENTRIES = 64;
const CACHE_CHARS = 64 * 1024;

export function canHighlight(language: string): boolean {
  return Object.hasOwn(GRAMMARS, language);
}

let core: Promise<HighlighterCore> | undefined;
const loaded = new Map<string, Promise<void>>();
const cache = new Map<string, HighlightedLines>();
let foregrounds: { light: string; dark: string } | undefined;

function highlighter(): Promise<HighlighterCore> {
  core ??= (async () => {
    const [{ createHighlighterCore }, { createJavaScriptRawEngine }] = await Promise.all([
      import("@shikijs/core"),
      import("@shikijs/engine-javascript/raw"),
    ]);
    const made = await createHighlighterCore({
      themes: [import("@shikijs/themes/light-plus"), import("@shikijs/themes/dark-plus")],
      langs: [],
      engine: createJavaScriptRawEngine(),
    });
    foregrounds = { light: made.getTheme(LIGHT).fg.toLowerCase(), dark: made.getTheme(DARK).fg.toLowerCase() };
    return made;
  })();
  // A failed load is not kept: the next request tries again.
  core.catch(() => { core = undefined; });
  return core;
}

async function withLanguage(language: string): Promise<HighlighterCore> {
  const made = await highlighter();
  let ready = loaded.get(language);
  if (!ready) {
    ready = GRAMMARS[language]().then((grammar) => made.loadLanguage(...grammar.default));
    loaded.set(language, ready);
    ready.catch(() => loaded.delete(language));
  }
  await ready;
  return made;
}

const key = (code: string, language: string) => `${language}\u0000${code}`;

/** Check the whole block, including its unfinished line, before choosing a folded preview. */
export function withinHighlightBudget(code: string, lineCount?: number): boolean {
  if (code.length > MAX_HIGHLIGHT_CHARS) return false;
  if (lineCount !== undefined) return lineCount <= MAX_HIGHLIGHT_LINES;
  let lines = 1;
  for (let index = code.indexOf("\n"); index !== -1; index = code.indexOf("\n", index + 1)) {
    if (++lines > MAX_HIGHLIGHT_LINES) return false;
  }
  return true;
}

/** The highlighted lines already computed for this code, without waiting; for a first paint in colour. */
export function peekHighlight(code: string, language: string): HighlightedLines | undefined {
  return code.length <= CACHE_CHARS ? cache.get(key(code, language)) : undefined;
}

/** One slice's tokens in both themes, and the grammar's state after its last line. */
function tokenize(made: HighlighterCore, language: string, code: string, grammarState: GrammarState | undefined) {
  const themed: ThemedTokenWithVariants[][] = made.codeToTokensWithThemes(code, {
    lang: language,
    themes: { light: LIGHT, dark: DARK },
    tokenizeMaxLineLength: MAX_LINE_LENGTH,
    colorReplacements: CONTRAST_REPLACEMENTS,
    grammarState,
  });
  const fg = foregrounds!;
  const lines: HighlightedLines = themed.map((line) => line.map((token) => {
    const light = token.variants.light?.color?.toLowerCase();
    const dark = token.variants.dark?.color?.toLowerCase();
    const style = token.variants.dark?.fontStyle ?? 0;
    return {
      content: token.content,
      light: light && light !== fg.light ? light : undefined,
      dark: dark && dark !== fg.dark ? dark : undefined,
      italic: (style & 1) !== 0 || undefined,
      bold: (style & 2) !== 0 || undefined,
    };
  }));
  return { lines, state: made.getLastGrammarState(themed) };
}

export type ProgressiveHighlight = {
  /** The lines tokenized so far, from the first one on. */
  lines: HighlightedLines;
  /** Tokenizes on until `line` (an index) is done, slice by slice, and stops early once nobody `wants` it. */
  upTo: (line: number, wanted?: () => boolean) => Promise<void>;
};

/**
 * A document tokenized from its top only as far as someone has looked (a long file in a diff). Calls may
 * overlap: each slice is tokenized once.
 */
export function progressiveHighlight(source: readonly string[], language: string): ProgressiveHighlight {
  const lines: HighlightedLines = [];
  let state: GrammarState | undefined;
  let slice: Promise<void> | undefined;
  const next = async (wanted?: () => boolean) => {
    const made = await withLanguage(language);
    if (lines.length > 0) await new Promise((resolve) => setTimeout(resolve, 0));
    // The view can disappear while the grammar loads or between slices. Another caller sharing
    // this slice can still advance on its next pass through upTo.
    if (wanted && !wanted()) return;
    const done = tokenize(made, language, source.slice(lines.length, lines.length + SLICE_LINES).join("\n"), state);
    state = done.state;
    lines.push(...done.lines);
  };
  return {
    lines,
    upTo: async (line, wanted) => {
      while (lines.length <= line && lines.length < source.length && (!wanted || wanted())) {
        slice ??= next(wanted).finally(() => { slice = undefined; });
        await slice;
      }
    },
  };
}

/**
 * The code's lines in tokens of both themes, or `undefined` when it is shown plain (an unknown language,
 * code past the limits, or a grammar that failed to load or run).
 */
export async function highlight(code: string, language: string, wanted?: () => boolean): Promise<HighlightedLines | undefined> {
  if (!canHighlight(language) || !withinHighlightBudget(code) || (wanted && !wanted())) return undefined;
  const hit = peekHighlight(code, language);
  if (hit) return hit;
  try {
    const source = code.split("\n");
    const document = progressiveHighlight(source, language);
    await document.upTo(Infinity, wanted);
    const { lines } = document;
    if (lines.length !== source.length || (wanted && !wanted())) return undefined;
    if (code.length <= CACHE_CHARS) {
      cache.set(key(code, language), lines);
      if (cache.size > CACHE_ENTRIES) cache.delete(cache.keys().next().value as string);
    }
    return lines;
  } catch {
    return undefined;
  }
}

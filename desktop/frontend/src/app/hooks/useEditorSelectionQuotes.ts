/*
 * ⌘L in the IDE's editor quotes the selection into the Agent panel's composer (DT-D12, REC-06,
 * IDE_COMPONENT_REUSE_PLAN.md §2.3). A quote is the client's own excerpt of what the read-only editor
 * shows: the path, the lines, the file revision the editor read, the checkout it came from and the
 * text. It is not a Core reference and never rides in contextPaths (Core takes plain workspace paths
 * there, with no lines, revision or worktree); on send it is written into the message text, under a
 * header that says what it is, so the user and the agent both read it as quoted text.
 */
import { useCallback, useRef, useState } from "react";
import { languageFromPath } from "../../lib/code-language";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { checkoutName } from "../../components/ide/checkout-endpoint";
import { selectionIn } from "../../components/ide/code/CodeView";
import type { IdeState } from "../../workbench/store/types";

export type EditorSelectionQuote = {
  /** Path, lines, revision and checkout: the same selection quoted twice is one quote. */
  id: string;
  /** Checkout-relative, forward slashes. */
  path: string;
  /** 1-based, inclusive: the lines the snippet holds. */
  startLine: number;
  endLine: number;
  /** WorkspaceFile.revision of the text the editor showed: what was read, not a lock Core checks. */
  revision: string;
  /** The checkout the editor read from, as the IDE names it (project checkout or worktree branch). */
  checkoutLabel: string;
  snippet: string;
  /** The selection ran past the bounds; the snippet and endLine stop where it was cut. */
  truncated: boolean;
};

/** What the editor reports for its selection (components/ide/code/CodeView.tsx selectionIn). */
export type EditorSelection = {
  path: string;
  revision: string;
  startLine: number;
  endLine: number;
  text: string;
};

export const QUOTE_MAX = 8;
export const QUOTE_MAX_LINES = 200;
export const QUOTE_MAX_BYTES = 8 * 1024;

const encoder = new TextEncoder();
const bytes = (text: string) => encoder.encode(text).length;

/** The longest prefix of text within max UTF-8 bytes, never splitting a code point. */
function cutToBytes(text: string, max: number): string {
  let used = 0;
  let end = 0;
  for (const char of text) {
    const size = bytes(char);
    if (used + size > max) break;
    used += size;
    end += char.length;
  }
  return text.slice(0, end);
}

/**
 * The quote of a selection, or null when nothing is selected. At most QUOTE_MAX_LINES lines and
 * QUOTE_MAX_BYTES bytes: whole lines while they fit, and only a lone first line too long for the bound
 * is cut inside. A cut quote says so and its endLine is the last line it holds.
 */
export function quoteSelection(selection: EditorSelection, checkoutLabel: string): EditorSelectionQuote | null {
  if (!selection.text.trim()) return null;
  const lines = selection.text.replace(/\r\n?/g, "\n").split("\n");
  let kept = lines.slice(0, QUOTE_MAX_LINES);
  let truncated = kept.length < lines.length;
  let used = 0;
  let fit = 0;
  for (const line of kept) {
    const size = bytes(line) + (fit > 0 ? 1 : 0);
    if (used + size > QUOTE_MAX_BYTES) break;
    used += size;
    fit += 1;
  }
  if (fit < kept.length) {
    truncated = true;
    kept = fit > 0 ? kept.slice(0, fit) : [cutToBytes(kept[0], QUOTE_MAX_BYTES)];
  }
  const endLine = selection.startLine + kept.length - 1;
  return {
    id: [checkoutLabel, selection.path, selection.revision, selection.startLine, endLine].join("\n"),
    path: selection.path,
    startLine: selection.startLine,
    endLine,
    revision: selection.revision,
    checkoutLabel,
    snippet: kept.join("\n"),
    truncated,
  };
}

/**
 * The selection of the IDE editor group holding focus, else of the active group, as a quote; null when
 * nothing is selected there.
 */
export function quoteFocusedEditor(ide: Pick<IdeState, "activeGroupId" | "checkout">, labels: AppCopy): EditorSelectionQuote | null {
  const groupId = document.activeElement?.closest<HTMLElement>("[data-ide-group]")?.dataset.ideGroup ?? ide.activeGroupId;
  const group = document.querySelector<HTMLElement>(`[data-ide-group="${groupId}"]`);
  const selection = group ? selectionIn(group) : null;
  return selection ? quoteSelection(selection, checkoutName(ide.checkout, labels)) : null;
}

/** "12" or "12-30". */
export function quoteLines(quote: Pick<EditorSelectionQuote, "startLine" | "endLine">): string {
  return quote.startLine === quote.endLine ? String(quote.startLine) : `${quote.startLine}-${quote.endLine}`;
}

/** A short form of the revision for display; Core's revisions are hex digests. */
export function shortRevision(revision: string): string {
  return revision.length > 12 ? revision.slice(0, 12) : revision;
}

/** A fence longer than any backtick run in the code, so the code can never close it. */
function fenceFor(code: string): string {
  const longest = Math.max(0, ...(code.match(/`+/g) ?? []).map((run) => run.length));
  return "`".repeat(Math.max(3, longest + 1));
}

export type QuoteCopy = {
  /** Heads the quotes in the sent text: says they are excerpts from the user's editor. */
  header: string;
  /** "{checkout}", "{revision}": where the text was read. */
  source: string;
  /** Said of a quote cut at the bounds. */
  truncated: string;
};

/** The message text with the quotes written in after it; the text alone when there are none. */
export function composeQuotedInput(task: string, quotes: readonly EditorSelectionQuote[], copy: QuoteCopy): string {
  if (!quotes.length) return task;
  const blocks = quotes.map((quote) => {
    const fence = fenceFor(quote.snippet);
    const source = copy.source.replace("{checkout}", quote.checkoutLabel).replace("{revision}", shortRevision(quote.revision));
    const head = `${quote.path}:${quoteLines(quote)} (${source}${quote.truncated ? `; ${copy.truncated}` : ""})`;
    return `${head}\n${fence}${languageFromPath(quote.path)}\n${quote.snippet}\n${fence}`;
  });
  return `${task}\n\n${copy.header}\n\n${blocks.join("\n\n")}`;
}

export type AddQuoteResult = "added" | "present" | "full";

/** A composer's quotes: added by ⌘L, removed by their chip, cleared when the message is sent. */
export function useEditorSelectionQuotes() {
  const [quotes, setQuotes] = useState<EditorSelectionQuote[]>([]);
  // The list as last set, so add can answer at once: a state updater may run only at the next render.
  const latest = useRef(quotes);
  const set = useCallback((next: EditorSelectionQuote[]) => {
    latest.current = next;
    setQuotes(next);
  }, []);
  const add = useCallback((quote: EditorSelectionQuote): AddQuoteResult => {
    const current = latest.current;
    if (current.some((item) => item.id === quote.id)) return "present";
    if (current.length >= QUOTE_MAX) return "full";
    set([...current, quote]);
    return "added";
  }, [set]);
  const remove = useCallback((id: string) => set(latest.current.filter((item) => item.id !== id)), [set]);
  const clear = useCallback(() => set([]), [set]);
  return { quotes, add, remove, clear };
}

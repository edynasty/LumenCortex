/*
 * ⌘L in the IDE's editor quotes the selection into the Agent panel's composer (DT-D12, REC-06,
 * IDE_COMPONENT_REUSE_PLAN.md §2.3). A quote is the client's own excerpt of what the read-only editor
 * shows: the path, the lines, the file revision the editor read, the checkout it came from and the
 * text. It is not a Core reference and never rides in contextPaths (Core takes plain workspace paths
 * there, with no lines, revision or worktree); on send it is written into the message text, under a
 * header that says what it is, so the user and the agent both read it as quoted text.
 *
 * A quote belongs to one composer target (CP-F03): the thread it was added to, or a new conversation's
 * draft, in the project it was read in. The window keeps every target's quotes in one store keyed like
 * the drafts (a thread's id, or the new conversation's own key), so a composer that moves to another
 * thread shows that thread's quotes and finds the first thread's again on its way back. Whether a quote
 * may go to the target is decided from identities, never from names: the project path and the checkout
 * key ("" for the project checkout, else the Host's opaque checkout identity). A quote from
 * another checkout of the same project waits for the user's confirmation for that target; one from
 * another project, or towards a checkout this client cannot identify, cannot be sent as is.
 */
import { useCallback, useMemo, useRef, useState } from "react";
import { languageFromPath } from "../../lib/code-language";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { checkoutName } from "../../components/ide/checkout-endpoint";
import { selectionIn } from "../../components/ide/code/CodeView";
import { diffSelectionIn } from "../../components/review/diff-selection";
import { sessionRuntime } from "../../lib/session-runtime";
import type { RuntimeKind, Session, SessionRuntimeView } from "../../types";
import type { IdeState } from "../../workbench/store/types";

export type EditorSelectionQuote = {
  /** Project, checkout, path, revision and lines: the same selection quoted twice is one quote. */
  id: string;
  /** The project the editor read it in (the window's workspace path). */
  workspace: string;
  /** The checkout's identity: "" for the project checkout, else the worktree path (Checkout.key). */
  checkoutKey: string;
  /** Checkout-relative, forward slashes. */
  path: string;
  /** 1-based, inclusive: the lines the snippet holds. */
  startLine: number;
  endLine: number;
  /** WorkspaceFile.revision of the text the editor showed: what was read, not a lock Core checks. */
  revision: string;
  /** The checkout the editor read from, as the IDE names it: for display only, never compared. */
  checkoutLabel: string;
  snippet: string;
  /** The selection ran past the bounds; the snippet and endLine stop where it was cut. */
  truncated: boolean;
  /** The target (QuoteTarget.id) the user confirmed this quote for, when it came from another checkout. */
  confirmedFor?: string;
};

/** Where the editor read a selection. */
export type QuoteSource = { workspace: string; checkoutKey: string; checkoutLabel: string };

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
export function quoteSelection(selection: EditorSelection, source: QuoteSource): EditorSelectionQuote | null {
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
    id: [source.workspace, source.checkoutKey, selection.path, selection.revision, selection.startLine, endLine].join("\n"),
    workspace: source.workspace,
    checkoutKey: source.checkoutKey,
    path: selection.path,
    startLine: selection.startLine,
    endLine,
    revision: selection.revision,
    checkoutLabel: source.checkoutLabel,
    snippet: kept.join("\n"),
    truncated,
  };
}

/**
 * The selection of the IDE editor group holding focus, else of the active group, as a quote; null when
 * nothing is selected there.
 */
export function quoteFocusedEditor(ide: Pick<IdeState, "activeGroupId" | "checkout">, workspace: string, labels: AppCopy): EditorSelectionQuote | null {
  const groupId = document.activeElement?.closest<HTMLElement>("[data-ide-group]")?.dataset.ideGroup ?? ide.activeGroupId;
  const group = document.querySelector<HTMLElement>(`[data-ide-group="${groupId}"]`);
  // A code editor's selection, else a diff editor's new-side lines (CP-F09).
  const selection = group ? selectionIn(group) ?? diffSelectionIn(group) : null;
  if (!selection) return null;
  return quoteSelection(selection, { workspace, checkoutKey: ide.checkout.key, checkoutLabel: checkoutName(ide.checkout, labels) });
}

/**
 * Where a composer would send its quotes: the project and checkout of the thread it shows, or what a
 * new conversation would run on. `checkoutKey` is null when this client cannot identify the checkout: a
 * new worktree (it does not exist yet), or a worktree with no checkout identity from the Host.
 * `id` changes whenever the target does, so a confirmation given for one target never carries over.
 */
export type QuoteTarget = { workspace: string; checkoutKey: string | null; label: string; id: string };

export function quoteTargetOf(
  input: { workspace: string; session?: Session; runtime?: SessionRuntimeView; runtimeKind: RuntimeKind; draftKey: string },
  labels: { scmCheckout: string; quoteTargetNewWorktree: string; quoteTargetUnknown: string },
): QuoteTarget {
  const { workspace, session, runtimeKind, draftKey } = input;
  let checkoutKey: string | null;
  let label: string;
  if (session) {
    // The session's runtime with its checkout once Core named it (useResolvedRuntime); without one a
    // worktree or unrecorded runtime is an unknown checkout, never the project's (CP-F03).
    const runtime = input.runtime ?? sessionRuntime(session, workspace);
    if (runtime.kind === "worktree" && runtime.checkoutIdentity) {
      checkoutKey = runtime.checkoutIdentity;
      label = runtime.branch || labels.quoteTargetUnknown;
    } else if (runtime.kind === "local") {
      checkoutKey = "";
      label = labels.scmCheckout;
    } else {
      checkoutKey = null;
      label = runtime.branch || labels.quoteTargetUnknown;
    }
  } else if (runtimeKind === "worktree") {
    checkoutKey = null;
    label = labels.quoteTargetNewWorktree;
  } else {
    checkoutKey = "";
    label = labels.scmCheckout;
  }
  const where = checkoutKey ?? `?${session ? `session:${session.id}` : `draft:${draftKey}:${runtimeKind}`}`;
  return { workspace, checkoutKey, label, id: `${workspace}\n${where}` };
}

/**
 * - match: read in the target's own checkout;
 * - confirmed: another checkout of the same project, and the user confirmed it for this target;
 * - mismatch: another (or an unidentifiable) checkout, waiting for that confirmation;
 * - foreign: read in another project; it cannot be sent there at all.
 */
export type QuoteStatus = "match" | "confirmed" | "mismatch" | "foreign";

export function quoteStatus(quote: EditorSelectionQuote, target: QuoteTarget): QuoteStatus {
  if (quote.workspace !== target.workspace) return "foreign";
  if (target.checkoutKey !== null && quote.checkoutKey === target.checkoutKey) return "match";
  return quote.confirmedFor === target.id ? "confirmed" : "mismatch";
}

/** Whether every quote may go to the target as it stands. */
export function quotesSendable(quotes: readonly EditorSelectionQuote[], target: QuoteTarget): boolean {
  return quotes.every((quote) => {
    const status = quoteStatus(quote, target);
    return status === "match" || status === "confirmed";
  });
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
  /** "{checkout}": a quote taken from a worktree diff, which records no file revision. */
  sourceDiff: string;
  /** Said of a quote cut at the bounds. */
  truncated: string;
  /** Said of a quote the user confirmed from another checkout than the conversation's. */
  otherCheckout?: string;
};

/** The message text with the quotes written in after it; the text alone when there are none. */
export function composeQuotedInput(task: string, quotes: readonly EditorSelectionQuote[], copy: QuoteCopy, target?: QuoteTarget): string {
  if (!quotes.length) return task;
  const blocks = quotes.map((quote) => {
    const fence = fenceFor(quote.snippet);
    const source = quote.revision
      ? fill(copy.source, { checkout: quote.checkoutLabel, revision: shortRevision(quote.revision) })
      : fill(copy.sourceDiff, { checkout: quote.checkoutLabel });
    const notes = [source];
    if (target && copy.otherCheckout && quoteStatus(quote, target) === "confirmed") notes.push(copy.otherCheckout);
    if (quote.truncated) notes.push(copy.truncated);
    const head = `${quote.path}:${quoteLines(quote)} (${notes.join("; ")})`;
    return `${head}\n${fence}${languageFromPath(quote.path)}\n${quote.snippet}\n${fence}`;
  });
  return `${task}\n\n${copy.header}\n\n${blocks.join("\n\n")}`;
}

/**
 * The inverse of composeQuotedInput, for a sent message (CP-F02): what the user typed and the excerpt
 * section, split at the first excerpt header of any locale the message may have been sent in. A message
 * without one is all typed text.
 */
export function splitQuotedText(content: string, headers: readonly string[]): { typed: string; header: string; excerpts: string } | null {
  let best: { at: number; header: string } | null = null;
  for (const header of headers) {
    const at = content.indexOf(`\n\n${header}\n\n`);
    if (at >= 0 && (!best || at < best.at)) best = { at, header };
  }
  if (!best) return null;
  return {
    typed: content.slice(0, best.at),
    header: best.header,
    excerpts: content.slice(best.at + best.header.length + 4),
  };
}

export type AddQuoteResult = "added" | "present" | "full";

const NO_QUOTES: readonly EditorSelectionQuote[] = [];

type QuoteMap = Readonly<Record<string, readonly EditorSelectionQuote[]>>;

/**
 * The window's quotes, one list per composer target (a thread's id, or a new conversation's key), in
 * memory only. `get` answers at once: a state updater may run only at the next render.
 */
export type ComposerQuotes = {
  map: QuoteMap;
  get: () => QuoteMap;
  update: (change: (map: QuoteMap) => QuoteMap) => void;
};

export function useComposerQuotes(): ComposerQuotes {
  const [map, setMap] = useState<QuoteMap>({});
  const latest = useRef(map);
  const get = useCallback(() => latest.current, []);
  const update = useCallback((change: (current: QuoteMap) => QuoteMap) => {
    const next = change(latest.current);
    if (next === latest.current) return;
    latest.current = next;
    setMap(next);
  }, []);
  return useMemo(() => ({ map, get, update }), [map, get, update]);
}

/**
 * Bounded clean-up: keeps only quotes read in `workspace` and only the lists of targets `live` names (the
 * project's threads and its new-conversation keys). Another project's quotes leave with its window
 * contents, a deleted or archived thread's with the thread.
 */
export function pruneComposerQuotes(map: QuoteMap, workspace: string, live: (key: string) => boolean): QuoteMap {
  let changed = false;
  const next: Record<string, readonly EditorSelectionQuote[]> = {};
  for (const [key, list] of Object.entries(map)) {
    const kept = live(key) ? list.filter((quote) => quote.workspace === workspace) : NO_QUOTES;
    if (kept.length !== list.length) changed = true;
    if (kept.length) next[key] = kept;
  }
  return changed ? next : map;
}

/**
 * One target's quotes: added by ⌘L, removed by their chip, confirmed for a target, cleared when the
 * message is sent. Every action is bound to the key of the render that produced it, like the draft's
 * setter: a send that started on one thread clears that thread's quotes even if the user moved on.
 */
export function useEditorSelectionQuotes(store: ComposerQuotes, key: string) {
  const quotes = store.map[key] ?? NO_QUOTES;
  const { get, update } = store;
  const change = useCallback((edit: (list: readonly EditorSelectionQuote[]) => readonly EditorSelectionQuote[]) => {
    update((map) => {
      const previous = map[key] ?? NO_QUOTES;
      const next = edit(previous);
      if (next === previous) return map;
      const updated = { ...map };
      if (next.length) updated[key] = next;
      else delete updated[key];
      return updated;
    });
  }, [key, update]);
  const add = useCallback((quote: EditorSelectionQuote): AddQuoteResult => {
    const current = get()[key] ?? NO_QUOTES;
    if (current.some((item) => item.id === quote.id)) return "present";
    if (current.length >= QUOTE_MAX) return "full";
    change((list) => [...list, quote]);
    return "added";
  }, [change, get, key]);
  const remove = useCallback((id: string) => change((list) => list.filter((item) => item.id !== id)), [change]);
  const confirm = useCallback((id: string, targetId: string) => change((list) => list.map((item) => (
    item.id === id ? { ...item, confirmedFor: targetId } : item
  ))), [change]);
  // An older submission may settle after another quote was added to this key.
  const clear = useCallback(() => {
    if (quotes.length) change((list) => list === quotes ? NO_QUOTES : list.filter((item) => !quotes.includes(item)));
  }, [change, quotes]);
  return { quotes, add, remove, confirm, clear };
}

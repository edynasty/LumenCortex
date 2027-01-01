/*
 * The IDE's Search: Core's SearchText over the checkout the IDE works on (module-3-ide/DESIGN.md §4;
 * ripgrep, fixed strings, bounded by Core), as you type and on Enter. Results group by file in Core's
 * order; a match previews the file at its line, a double-click keeps it. A file's own search (Search in
 * This File) shows as a scope chip that can be cleared. Another checkout searches again for what is
 * typed. An emptied field (typed away or its clear button) drops the results with it; Escape is left to
 * the side bar's drawer, which closes and keeps what was typed.
 */
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { SearchMatch, SearchResult } from "../../types";
import { baseName } from "../../workbench/ide/resources";
import type { CheckoutEndpoint } from "./checkout-endpoint";

const SEARCH_LIMIT = 500;
const TYPE_DELAY_MS = 300;
const MIN_TYPED = 2;
/** Characters of a long line kept before its first match. */
const LEAD = 28;

type Props = {
  workspace: string;
  endpoint: CheckoutEndpoint;
  labels: AppCopy;
  /** Bumped to put the caret in the search field (⇧⌘F, Search in This File). */
  focusRequest: number;
  /** A path to search within; "" is the whole checkout. */
  scope: string;
  onScopeChange: (path: string) => void;
  onOpenMatch: (path: string, line: number, preview: boolean) => void;
};

export type MatchGroup = { path: string; matches: SearchMatch[] };

export function groupMatches(matches: readonly SearchMatch[]): MatchGroup[] {
  const groups: MatchGroup[] = [];
  const at = new Map<string, MatchGroup>();
  for (const match of matches) {
    let group = at.get(match.path);
    if (!group) {
      group = { path: match.path, matches: [] };
      at.set(match.path, group);
      groups.push(group);
    }
    group.matches.push(match);
  }
  return groups;
}

/** A line cut to show its first match, split into plain and matching runs (case-sensitive, as Core matched). */
export function matchRuns(text: string, query: string): { text: string; hit: boolean }[] {
  const line = text.replace(/\s+$/, "");
  let start = line.length - line.trimStart().length;
  const first = query ? line.indexOf(query, start) : -1;
  if (first - start > LEAD) start = first - LEAD;
  const shown = (start > 0 && line.slice(0, start).trim() ? "…" : "") + line.slice(start);
  if (!query) return [{ text: shown, hit: false }];
  const runs: { text: string; hit: boolean }[] = [];
  let from = 0;
  for (let i = shown.indexOf(query); i !== -1; i = shown.indexOf(query, i + query.length)) {
    if (i > from) runs.push({ text: shown.slice(from, i), hit: false });
    runs.push({ text: query, hit: true });
    from = i + query.length;
  }
  if (from < shown.length) runs.push({ text: shown.slice(from), hit: false });
  return runs;
}

export function SearchView({ workspace, endpoint, labels, focusRequest, scope, onScopeChange, onOpenMatch }: Props) {
  const [query, setQuery] = useState("");
  const [result, setResult] = useState<{ query: string; scope: string; value: SearchResult } | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [folded, setFolded] = useState<Record<string, boolean>>({});
  const input = useRef<HTMLInputElement>(null);
  const latest = useRef(0);
  const typedTimer = useRef<number>();
  const needle = query.trim();

  const run = (text: string, path: string) => {
    // An explicit search uses the same query as the pending typed search, so don't send both.
    window.clearTimeout(typedTimer.current);
    typedTimer.current = undefined;
    const request = ++latest.current;
    const wanted = text.trim();
    if (!wanted) {
      setResult(null);
      setError("");
      setLoading(false);
      return;
    }
    setLoading(true);
    endpoint.searchText(wanted, path, SEARCH_LIMIT)
      .then((value) => {
        if (request !== latest.current) return;
        setResult({ query: wanted, scope: path, value });
        setFolded({});
        setError("");
      })
      .catch((err) => {
        if (request !== latest.current) return;
        setResult(null);
        setError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (request === latest.current) setLoading(false);
      });
  };
  const runRef = useRef(run);
  runRef.current = run;

  // Results belong to the scope they were searched in, and the chip names the current one: a scope
  // change drops the shown results and any answer still on its way (a search as you type re-runs).
  const scopeSeen = useRef(scope);
  useEffect(() => {
    if (scopeSeen.current === scope) return;
    scopeSeen.current = scope;
    latest.current += 1;
    setResult(null);
    setError("");
    setLoading(false);
  }, [scope]);
  // As you type: after a pause, once there is enough to look for. A new project clears the results.
  useEffect(() => {
    if (needle.length < MIN_TYPED) return;
    const timer = window.setTimeout(() => runRef.current(needle, scope), TYPE_DELAY_MS);
    typedTimer.current = timer;
    return () => {
      window.clearTimeout(timer);
      if (typedTimer.current === timer) typedTimer.current = undefined;
    };
  }, [needle, scope, endpoint]);
  useEffect(() => {
    latest.current += 1;
    setResult(null);
    setError("");
    setLoading(false);
  }, [workspace, endpoint]);

  useEffect(() => {
    if (focusRequest === 0) return;
    input.current?.focus();
    input.current?.select();
  }, [focusRequest]);

  const groups = useMemo(() => groupMatches(result?.value.matches ?? []), [result]);

  const change = (text: string) => {
    setQuery(text);
    // Results belong to the normalized query, not to whatever text replaces it. Drop the old
    // answer and pending read immediately, including when the new query is shorter than MIN_TYPED.
    if (text.trim() !== needle) run("", scope);
  };
  const clear = () => {
    change("");
    input.current?.focus();
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key !== "Enter" || event.nativeEvent.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    run(query, scope);
  };

  return (
    <section className="ide-view" aria-label={labels.ideSearch}>
      <header className="ide-view-head">
        <h2>{labels.ideSearch}</h2>
        <span className="ide-view-actions">
          <IconButton size="sm" label={labels.filesRefresh} icon={<Icon name="refresh" size={14} />} disabled={!query.trim()} onClick={() => run(query, scope)} />
        </span>
      </header>
      <div className="search-field ide-search-field">
        <Icon name="search" size={14} />
        <input
          ref={input}
          value={query}
          placeholder={labels.ideSearchPlaceholder}
          aria-label={labels.ideSearchPlaceholder}
          aria-describedby="ide-search-hint"
          spellCheck={false}
          onChange={(event) => change(event.target.value)}
          onKeyDown={onKeyDown}
        />
        {query ? <IconButton size="sm" className="ide-search-clear" label={labels.ideSearchClear} icon={<Icon name="close" size={12} />} onClick={clear} /> : null}
      </div>
      {scope ? (
        <div className="ide-search-scope">
          <Icon name="file" size={12} />
          <span title={scope}>{scope}</span>
          <IconButton size="sm" label={labels.close} icon={<Icon name="close" size={12} />} onClick={() => onScopeChange("")} />
        </div>
      ) : null}
      <p id="ide-search-hint" className="ide-view-note">{labels.ideSearchHint}</p>
      <div className="ide-search-results" aria-busy={loading}>
        {error ? <p className="ide-view-note is-error" role="alert">{`${labels.ideSearchFailed}: ${error}`}</p> : null}
        {result && !result.value.truncated && groups.length === 0 && !error ? <p className="ide-view-note">{labels.ideSearchEmpty}</p> : null}
        {result && groups.length > 0 ? (
          <p className="ide-view-note" role="status">{labels.ideSearchSummary(result.value.matches.length, groups.length)}</p>
        ) : null}
        {groups.map((group) => {
          const open = !folded[group.path];
          const dir = group.path.slice(0, Math.max(0, group.path.lastIndexOf("/")));
          return (
            <div key={group.path} className="ide-search-file">
              <button
                type="button"
                className="ide-search-file-head"
                aria-expanded={open}
                title={group.path}
                onClick={() => setFolded((current) => ({ ...current, [group.path]: open }))}
              >
                <Icon name={open ? "collapse" : "expand"} size={12} />
                <span className="ide-search-file-name">{baseName(group.path)}</span>
                {dir ? <span className="ide-search-file-dir">{dir}</span> : null}
                <span className="ide-count">{group.matches.length}</span>
              </button>
              {open && group.matches.map((match) => (
                <button
                  key={`${match.line}:${match.column ?? 0}`}
                  type="button"
                  className="ide-search-match"
                  title={`${group.path}:${match.line}`}
                  onClick={() => onOpenMatch(match.path, match.line, true)}
                  onDoubleClick={() => onOpenMatch(match.path, match.line, false)}
                >
                  <span className="ide-search-line">{match.line}</span>
                  <span className="ide-search-text">
                    {matchRuns(match.text, result?.query ?? "").map((run, i) => (run.hit ? <mark key={i}>{run.text}</mark> : <span key={i}>{run.text}</span>))}
                  </span>
                </button>
              ))}
            </div>
          );
        })}
        {result?.value.truncated ? <p className="ide-view-note">{labels.ideSearchTruncated}</p> : null}
      </div>
    </section>
  );
}

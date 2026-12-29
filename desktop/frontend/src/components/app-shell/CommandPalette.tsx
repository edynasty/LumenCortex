/*
 * The command palette and Go to File: one overlay (module-1-shell DESIGN §8.2, interaction spec §7.4).
 * Opened with ⌘K it searches commands, threads and settings; opened with ⌘P it finds files. A prefix
 * switches either way: `>` commands only, `/` files. ↑/↓ move, Enter runs (never while an input method
 * is composing; while the files for the query on screen are still being found, it waits for them and opens
 * the first), Esc closes and gives the focus back. Every entry maps to an existing action.
 */
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import type { FileResult } from "../../types";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { matchRank, normalizeQuery } from "../../lib/search-text";
import { namePattern, rankPaths } from "../../workbench/ide/quick-open";
import { baseName } from "../../workbench/ide/resources";
import { fileGlyph } from "../inspector/FilesPanel";
import { Icon } from "../primitives/Icon";
import { Modal } from "../primitives/Modal";
import { useListCursor } from "../primitives/useListCursor";
import { searchSettings, type SettingEntry } from "../settings/settings-registry";
import { paneIcon, paneTitle } from "../settings/SettingsNav";
import { useSettingsSearch } from "../settings/SettingsSearch";
import type { ThreadGroup } from "../../lib/thread-groups";

/** At most this many threads, and settings, in a mixed search; the commands are all listed (DESIGN §8.2). */
const SECTION_MAX = 8;
const RECENT_MAX = 5;
const RECENT_KEY = "lcx-palette-recent";
const FIND_LIMIT = 500;
const FILES_SHOWN = 50;
const TYPE_DELAY_MS = 120;

export type PaletteAction = {
  /** Stable across renders and languages: the recently used list keeps it. */
  id: string;
  icon: ReactNode;
  label: string;
  /** Normalised texts it is found by (its title in every language); the label when absent. */
  titles?: readonly string[];
  keys?: string;
  run: () => void;
};

/** How the overlay was opened: the search with no prefix. */
export type PaletteEntry = "commands" | "files";

type Props = {
  entry: PaletteEntry;
  labels: AppCopy;
  locale: Locale;
  groups: ThreadGroup[];
  actions: PaletteAction[];
  /** Files of recently used editors, most recent first; null without a project (no file search). */
  recentFiles: string[] | null;
  /** Core's file search in the checkout the IDE works on. */
  findFiles: (pattern: string, path: string, limit: number) => Promise<FileResult>;
  onOpenThread: (sessionId: string) => void;
  onOpenFile: (path: string) => void;
  onOpenSetting: (entry: SettingEntry) => void;
  onClose: () => void;
};

type Row = { id: string; icon: ReactNode; label: string; detail?: string; keys?: string; run: () => void };
type Section = { key: string; label?: string; rows: Row[] };
type Found = { query: string; paths: string[]; truncated: boolean };

function readRecent(): string[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(RECENT_KEY) ?? "[]");
    return Array.isArray(value) ? value.filter((id): id is string => typeof id === "string").slice(0, RECENT_MAX) : [];
  } catch {
    return [];
  }
}

function noteRecent(id: string) {
  const next = [id, ...readRecent().filter((each) => each !== id)].slice(0, RECENT_MAX);
  localStorage.setItem(RECENT_KEY, JSON.stringify(next));
}

/** Core's files for a name query, asked after a short pause; only the latest request's answer shows. */
function useFileSearch(query: string, enabled: boolean, findFiles: Props["findFiles"]) {
  const [found, setFound] = useState<Found | null>(null);
  const [error, setError] = useState("");
  const latest = useRef(0);
  const pattern = enabled ? namePattern(query) : "";
  useEffect(() => {
    const request = ++latest.current;
    if (!pattern) {
      setFound(null);
      setError("");
      return;
    }
    const timer = window.setTimeout(() => {
      findFiles(pattern, "", FIND_LIMIT)
        .then((result) => {
          if (request !== latest.current) return;
          setFound({ query, paths: rankPaths(result.paths, query, FILES_SHOWN), truncated: result.truncated || result.paths.length > FILES_SHOWN });
          setError("");
        })
        .catch((err) => {
          if (request !== latest.current) return;
          setFound(null);
          setError(err instanceof Error ? err.message : String(err));
        });
    }, TYPE_DELAY_MS);
    return () => window.clearTimeout(timer);
    // The query is read for ranking only when the pattern Core needs has changed or settled.
  }, [pattern, query, findFiles]);
  return { pattern, found, error, waiting: Boolean(pattern) && found?.query !== query && !error };
}

export function CommandPalette({ entry, labels, locale, groups, actions, recentFiles, findFiles, onOpenThread, onOpenFile, onOpenSetting, onClose }: Props) {
  const [query, setQuery] = useState("");
  const list = useRef<HTMLDivElement>(null);
  const [recent] = useState(readRecent);
  const settings = useSettingsSearch(locale);

  const prefix = query.startsWith(">") ? "commands" : query.startsWith("/") ? "files" : null;
  const kind = prefix ?? (entry === "files" ? "files" : "mixed");
  const text = prefix ? query.slice(1) : query;
  const q = normalizeQuery(text);
  const files = useFileSearch(text, kind === "files" && recentFiles !== null, findFiles);

  const sections = useMemo((): Section[] => {
    const command = (action: PaletteAction): Row => ({
      ...action,
      run: () => {
        noteRecent(action.id);
        action.run();
      },
    });

    if (kind === "files") {
      if (recentFiles === null) return [];
      const paths = files.pattern ? files.found?.paths ?? [] : recentFiles.slice(0, FILES_SHOWN);
      return [{
        key: "files",
        rows: paths.map((path) => ({
          id: `file:${path}`,
          icon: <Icon name={fileGlyph({ name: baseName(path), path, kind: "file" })} size={15} />,
          label: baseName(path),
          detail: path.slice(0, Math.max(0, path.lastIndexOf("/"))) || undefined,
          run: () => onOpenFile(path),
        })),
      }];
    }

    if (!q) {
      const recentRows = recent.flatMap((id) => actions.filter((action) => action.id === id)).map(command);
      const rest = actions.filter((action) => !recent.includes(action.id)).map(command);
      return [
        { key: "recent", label: labels.paletteRecent, rows: recentRows },
        { key: "commands", label: labels.paletteActions, rows: rest },
      ].filter((section) => section.rows.length > 0);
    }

    const ranked = actions
      .map((action, order) => ({ action, order, rank: matchRank(action.titles ?? [normalizeQuery(action.label)], q) }))
      .filter((each) => each.rank >= 0)
      .sort((a, b) => a.rank - b.rank || a.order - b.order)
      .map((each) => command(each.action));
    if (kind === "commands") return ranked.length > 0 ? [{ key: "commands", label: labels.paletteActions, rows: ranked }] : [];

    const threads: Row[] = groups
      .filter((group) => group.key !== "archived")
      .flatMap((group) => group.sessions)
      .map((thread, order) => ({ thread, order, rank: matchRank([normalizeQuery(thread.title), normalizeQuery(thread.session.goal)], q) }))
      .filter((each) => each.rank >= 0)
      .sort((a, b) => a.rank - b.rank || a.order - b.order)
      .slice(0, SECTION_MAX)
      .map(({ thread }) => ({
        id: `thread:${thread.session.id}`,
        icon: <Icon name={thread.runtime.kind === "worktree" ? "worktree" : "discussion"} size={15} />,
        label: thread.title,
        run: () => onOpenThread(thread.session.id),
      }));
    const settingRows: Row[] = searchSettings(settings.entries, text).slice(0, SECTION_MAX).map((setting) => ({
      id: `setting:${setting.id}`,
      icon: <Icon name={paneIcon(setting.pane)} size={15} />,
      label: setting.title,
      detail: paneTitle(setting.pane, labels),
      run: () => onOpenSetting(setting),
    }));
    return [
      { key: "commands", label: labels.paletteActions, rows: ranked },
      { key: "threads", label: labels.paletteThreads, rows: threads },
      { key: "settings", label: labels.paletteSettings, rows: settingRows },
    ].filter((section) => section.rows.length > 0);
  }, [actions, files.found, files.pattern, groups, kind, labels, onOpenFile, onOpenSetting, onOpenThread, q, recent, recentFiles, settings.entries, text]);

  const flat = useMemo(() => sections.flatMap((section) => section.rows), [sections]);
  // A new query or new file results start the cursor at the top; the parent re-rendering does not.
  const listIdentity = useMemo(() => ({}), [query, files.found]);
  const { cursor, step, pointerMove } = useListCursor(flat.length, listIdentity);
  useEffect(() => {
    list.current?.querySelector(".is-cursor")?.scrollIntoView?.({ block: "nearest" });
  }, [cursor]);

  const run = (row: Row | undefined) => {
    if (!row) return;
    onClose();
    row.run();
  };

  // An Enter while the answer to the query on screen is out: the query it was for. The answer's first row
  // runs when it arrives; a further change of query drops it (even one that returns to the same text), a
  // failed search leaves nothing to run.
  const enterFor = useRef<string | null>(null);
  useEffect(() => {
    if (enterFor.current === null) return;
    // Any observed change of the query voids the Enter, before it can match the text again (S4V-F01).
    if (enterFor.current !== query) {
      enterFor.current = null;
      return;
    }
    if (files.waiting) return;
    enterFor.current = null;
    run(flat[0]);
  });

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "ArrowDown") {
      event.preventDefault();
      step(1);
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      step(-1);
    } else if (event.key === "Enter") {
      event.preventDefault();
      // The rows on screen may still be the answer to the query this one replaced (S4-IR-O01).
      if (files.waiting) enterFor.current = query;
      else run(flat[cursor]);
    }
  };

  const title = kind === "files" ? labels.ideQuickOpen : labels.commandPalette;
  const placeholder = kind === "files" ? labels.ideQuickOpenPlaceholder : kind === "commands" ? labels.paletteSearchCommands : labels.paletteSearch;
  let empty: { text: string; alert?: boolean } | null = null;
  if (kind === "files") {
    if (recentFiles === null) empty = { text: labels.paletteFilesNeedProject };
    else if (files.error) empty = { text: `${labels.ideQuickOpenFailed}: ${files.error}`, alert: true };
    else if (files.pattern && files.found && !files.found.truncated && flat.length === 0) empty = { text: labels.ideQuickOpenEmpty };
  } else if (flat.length === 0) {
    empty = { text: labels.paletteNoResults };
  }
  const hints: { key: string; label: string }[] = !q
    ? kind === "files"
      ? [{ key: ">", label: labels.paletteHintCommands }]
      : [...(recentFiles !== null ? [{ key: "/", label: labels.paletteHintFiles }] : []), ...(kind === "mixed" ? [{ key: ">", label: labels.paletteHintCommandsOnly }] : [])]
    : [];

  return (
    <Modal label={title} onClose={onClose} className="palette">
      <div className="palette-input">
        <Icon name={kind === "files" ? "file" : "search"} size={16} />
        <input
          // Not React's autoFocus: that focuses during the commit, before the focus trap records the
          // opener, and Escape would give the focus back to this field as it is removed.
          data-autofocus
          value={query}
          spellCheck={false}
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={onKeyDown}
          placeholder={placeholder}
          aria-label={title}
          role="combobox"
          aria-expanded={flat.length > 0}
          aria-controls={flat.length > 0 ? "command-palette-list" : undefined}
          aria-activedescendant={flat[cursor] ? `palette-${cursor}` : undefined}
          aria-busy={files.waiting}
          aria-describedby={hints.length > 0 ? "command-palette-hints" : undefined}
        />
        <kbd className="kbd">Esc</kbd>
      </div>
      <div className="palette-list" ref={list}>
        {empty && <p className="popover-empty" role={empty.alert ? "alert" : "status"}>{empty.text}</p>}
        <div role="listbox" id="command-palette-list" aria-label={title} hidden={flat.length === 0}>
          {sections.map((section) => (
            <div key={section.key} role="group" aria-label={section.label ?? title}>
              {section.label && <div className="menu-label" aria-hidden>{section.label}</div>}
              {section.rows.map((row) => {
                const index = flat.indexOf(row);
                return (
                  <button
                    key={row.id}
                    id={`palette-${index}`}
                    type="button"
                    role="option"
                    tabIndex={-1}
                    aria-selected={cursor === index}
                    className={`palette-row${cursor === index ? " is-cursor" : ""}`}
                    onMouseMove={pointerMove(index)}
                    onClick={() => run(row)}
                  >
                    <span className="palette-glyph">{row.icon}</span>
                    <span className="palette-label">{row.label}</span>
                    {row.detail && <span className="palette-detail">{row.detail}</span>}
                    {row.keys && <kbd className="kbd">{row.keys}</kbd>}
                  </button>
                );
              })}
            </div>
          ))}
        </div>
        {kind === "files" && !files.error && files.pattern && files.found?.truncated ? <p className="popover-empty">{labels.ideQuickOpenTruncated}</p> : null}
      </div>
      {hints.length > 0 && (
        <div className="palette-hints" id="command-palette-hints">
          {hints.map((hint) => (
            <span key={hint.key}><kbd className="kbd">{hint.key}</kbd> {hint.label}</span>
          ))}
        </div>
      )}
    </Modal>
  );
}

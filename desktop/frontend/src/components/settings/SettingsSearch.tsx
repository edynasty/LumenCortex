/*
 * Settings search (module-1-shell DESIGN §7.7): a field in the settings header and the results that
 * replace the pane while a query is typed. The field keeps the focus: ↑ ↓ move through the results
 * (a combobox over a listbox), Enter opens one, Esc clears the query before it closes anything. Text an
 * input method is still composing does not filter or open.
 */
import { useMemo, useRef, useState, type KeyboardEvent } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { keysFor } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { ScopeTag, type ScopeWhere } from "./ScopeTag";
import { searchSettings, settingsEntries, type SettingEffect, type SettingEntry } from "./settings-registry";

export type SettingsSearch = {
  /** Every searchable item in the interface language. */
  entries: readonly SettingEntry[];
  /** What the field shows, composition included. */
  text: string;
  /** The committed query the results come from. */
  query: string;
  results: SettingEntry[];
  active: number;
  setText: (text: string, composing: boolean) => void;
  setActive: (index: number) => void;
  clear: () => void;
};

export function useSettingsSearch(locale: Locale): SettingsSearch {
  const entries = useMemo(() => settingsEntries(locale), [locale]);
  const [text, setTextState] = useState("");
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const results = useMemo(() => searchSettings(entries, query), [entries, query]);
  return {
    entries,
    text,
    query,
    results,
    active: Math.min(active, Math.max(results.length - 1, 0)),
    setText: (next, composing) => {
      setTextState(next);
      if (composing) return;
      setQuery(next);
      setActive(0);
    },
    setActive,
    clear: () => {
      setTextState("");
      setQuery("");
      setActive(0);
    },
  };
}

export const resultId = (listId: string, index: number) => `${listId}-${index}`;

/**
 * ⌘F in Settings (the keymap's `settings.search`): the focus goes to the search field of the Settings
 * view on screen, its text selected so typing replaces the query. False when no view shows.
 */
export function focusSettingsSearch(doc: Document = document): boolean {
  const field = [...doc.querySelectorAll<HTMLInputElement>(".settings-search-input")].find((input) => !input.closest("[hidden]"));
  if (!field) return false;
  field.focus();
  field.select();
  return true;
}

export function SettingsSearchField({ search, labels, listId, onOpen }: {
  search: SettingsSearch;
  labels: AppCopy;
  listId: string;
  onOpen: (entry: SettingEntry) => void;
}) {
  const composing = useRef(false);
  const { results, active } = search;
  const showing = search.query.trim() !== "";
  // The list only exists while it has options; aria-controls and aria-expanded must not claim one otherwise.
  const listed = showing && results.length > 0;
  const chord = keysFor("settings.search")[0];

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    // An input method's Enter, Esc and arrows belong to its candidate window.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      if (results.length === 0) return;
      event.preventDefault();
      const step = event.key === "ArrowDown" ? 1 : -1;
      search.setActive((active + step + results.length) % results.length);
    } else if (event.key === "Enter") {
      if (!showing || !results[active]) return;
      event.preventDefault();
      onOpen(results[active]);
    } else if (event.key === "Escape" && search.text !== "") {
      // The sheet closes on Esc; with a query, Esc clears it first.
      event.preventDefault();
      event.stopPropagation();
      search.clear();
    }
  };

  return (
    <label className="search-field settings-search" role="search">
      <Icon name="search" size={13} />
      <input
        className="settings-search-input"
        type="text"
        role="combobox"
        aria-label={labels.settingsSearch}
        aria-expanded={listed}
        aria-controls={listed ? listId : undefined}
        aria-autocomplete="list"
        aria-activedescendant={showing && results[active] ? resultId(listId, active) : undefined}
        placeholder={labels.settingsSearch}
        autoComplete="off"
        spellCheck={false}
        value={search.text}
        onChange={(event) => search.setText(event.target.value, composing.current)}
        onCompositionStart={() => { composing.current = true; }}
        onCompositionEnd={(event) => {
          composing.current = false;
          search.setText(event.currentTarget.value, false);
        }}
        onKeyDown={onKeyDown}
      />
      {search.text !== "" ? (
        <button type="button" className="settings-search-clear" aria-label={labels.clearFilter} onClick={search.clear}>
          <Icon name="close" size={12} />
        </button>
      ) : chord && <kbd className="settings-search-key" aria-hidden>{chordLabel(chord)}</kbd>}
    </label>
  );
}

const EFFECT_LABEL: Record<SettingEffect, "effectNow" | "effectNextRun" | "effectMcpNextStart" | "effectNextOpen"> = {
  now: "effectNow",
  nextRun: "effectNextRun",
  mcpNextStart: "effectMcpNextStart",
  nextOpen: "effectNextOpen",
};

export function SettingsSearchResults({ search, labels, listId, where, paneTitle, paneIcon, onOpen }: {
  search: SettingsSearch;
  labels: AppCopy;
  listId: string;
  where: ScopeWhere;
  paneTitle: (entry: SettingEntry) => string;
  paneIcon: (entry: SettingEntry) => IconName;
  onOpen: (entry: SettingEntry) => void;
}) {
  const { results, active } = search;
  const count = labels.settingsSearchCount.replace("{count}", String(results.length));
  return (
    <div className="settings-results">
      <p className="sr-only" role="status">{results.length > 0 ? count : labels.settingsSearchEmpty.replace("{query}", search.query.trim())}</p>
      {results.length === 0 ? (
        <EmptyState icon={<Icon name="search" size={18} />} title={labels.settingsSearchEmpty.replace("{query}", search.query.trim())} />
      ) : (
        <div id={listId} className="settings-result-list" role="listbox" aria-label={labels.settingsSearchResults}>
          {results.map((entry, index) => (
            <div
              key={entry.id}
              id={resultId(listId, index)}
              role="option"
              aria-selected={index === active}
              className={`settings-result ${index === active ? "is-active" : ""}`}
              // The field keeps the focus; a click opens the result.
              onMouseDown={(event) => event.preventDefault()}
              onMouseMove={() => index !== active && search.setActive(index)}
              onClick={() => onOpen(entry)}
            >
              <Icon name={paneIcon(entry)} size={15} />
              <span className="settings-result-main">
                <span className="settings-result-title">{entry.title}</span>
                {/* Where it lives, then when it applies: a whole-pane result names its pane too. */}
                <span className="settings-result-path">
                  {paneTitle(entry)}
                  {entry.effect && ` · ${labels[EFFECT_LABEL[entry.effect]]}`}
                </span>
              </span>
              {entry.scopes.length > 0 && (
                <span className="settings-result-scopes">
                  {entry.scopes.map((scope) => <ScopeTag key={scope} scope={scope} labels={labels} where={where} />)}
                </span>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

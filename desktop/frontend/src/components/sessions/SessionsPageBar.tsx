/*
 * The layout switch stays on the right as the folder strip, search and sort share the available width.
 */
import { useRef, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { keysFor } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { Icon } from "../primitives/Icon";
import { SegmentedControl } from "../primitives/SegmentedControl";
import { DesktopSelect } from "../primitives/Select";
import type { SessionsLayout, SessionsSort } from "./sessions-model";

const SEARCH_CLASS = "sessions-search-input";

/** ⌘F on All Sessions (the keymap's `sessions.search`): focus and select the visible search field. */
export function focusSessionsSearch(doc: Document = document): boolean {
  const field = [...doc.querySelectorAll<HTMLInputElement>(`.${SEARCH_CLASS}`)].find((input) => !input.closest("[hidden]"));
  if (!field) return false;
  field.focus();
  field.select();
  return true;
}

type Props = {
  folders: ReactNode;
  text: string;
  sort: SessionsSort;
  layout: SessionsLayout;
  mapLabel: string;
  /** The count or state line: "12 sessions", "Showing the latest 5000". */
  summary: string;
  /** The page shows as much without the words: they are there for a screen reader. */
  quiet: boolean;
  labels: AppCopy;
  /** `composing` is true while an input method is composing: the text is not a query yet. */
  onText: (text: string, composing: boolean) => void;
  onSort: (sort: SessionsSort) => void;
  onLayout: (layout: SessionsLayout) => void;
};

export function SessionsPageBar({ folders, text, sort, layout, mapLabel, summary, quiet, labels, onText, onSort, onLayout }: Props) {
  const composing = useRef(false);
  const chord = keysFor("sessions.search")[0];
  return (
    <div className="page-tools">
      <div className="sessions-filters">
        {folders}
        <span className={quiet ? "sr-only" : "sessions-summary"} role="status" title={summary}>{summary}</span>
      </div>
      <div className="page-tools-end" onKeyDown={(event) => {
        if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
        const target = event.target as HTMLElement;
        if (!target.matches('.sessions-layout [role="radio"]')) return;
        const choices = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('.sessions-layout [role="radio"]')];
        const index = choices.indexOf(target as HTMLButtonElement);
        const next = event.key === "Home" ? 0 : event.key === "End" ? choices.length - 1
          : event.key === "ArrowLeft" || event.key === "ArrowUp" ? (index + choices.length - 1) % choices.length
          : event.key === "ArrowRight" || event.key === "ArrowDown" ? (index + 1) % choices.length : -1;
        if (next < 0) return;
        event.preventDefault();
        choices[next].focus();
        choices[next].click();
      }}>
        <label className="search-field page-search" role="search">
          <Icon name="search" size={13} />
          <input
            className={SEARCH_CLASS}
            type="text"
            aria-label={labels.sessionsSearch}
            placeholder={labels.sessionsSearch}
            autoComplete="off"
            spellCheck={false}
            value={text}
            onChange={(event) => onText(event.target.value, composing.current)}
            onCompositionStart={() => { composing.current = true; }}
            onCompositionEnd={(event) => {
              composing.current = false;
              onText(event.currentTarget.value, false);
            }}
            onKeyDown={(event) => {
              if (event.key !== "Escape" || text === "" || event.nativeEvent.isComposing) return;
              event.preventDefault();
              event.stopPropagation();
              onText("", false);
            }}
          />
          {text !== "" ? (
            <button type="button" className="page-search-clear" aria-label={labels.clearFilter} onClick={() => onText("", false)}>
              <Icon name="close" size={12} />
            </button>
          ) : chord && <kbd aria-hidden>{chordLabel(chord)}</kbd>}
        </label>
        <DesktopSelect
          className="sessions-sort"
          popoverPlacement="bottom"
          ariaLabel={labels.sessionsSort}
          value={sort}
          placeholder={labels.sessionsSort}
          onChange={(value) => onSort(value as SessionsSort)}
          options={[
            { value: "updated", label: labels.sessionsSortUpdated },
            { value: "created", label: labels.sessionsSortCreated },
            { value: "title", label: labels.sessionsSortTitle },
          ]}
        />
        <SegmentedControl
          className="sessions-layout"
          size="sm"
          ariaLabel={labels.sessionsLayout}
          value={layout}
          onChange={onLayout}
          options={[
            { value: "list", title: labels.sessionsList, label: <><Icon name="list" size={13} /><span>{labels.sessionsList}</span></> },
            { value: "board", title: labels.sessionsBoard, label: <><Icon name="board" size={13} /><span>{labels.sessionsBoard}</span></> },
            { value: "map", title: mapLabel, label: <><Icon name="graph" size={13} /><span>{mapLabel}</span></> },
          ]}
        />
      </div>
    </div>
  );
}

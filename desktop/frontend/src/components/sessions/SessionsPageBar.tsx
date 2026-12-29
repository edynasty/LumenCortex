/*
 * All Sessions' page bar (module-2-agents DESIGN §3.1): the folders, then search, sort and the List | Board
 * switch, on a second line where the page is too narrow for one. The bar works while the sessions load.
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

export function SessionsPageBar({ folders, text, sort, layout, summary, quiet, labels, onText, onSort, onLayout }: Props) {
  const composing = useRef(false);
  const chord = keysFor("sessions.search")[0];
  return (
    <div className="page-tools">
      {folders}
      <div className="page-tools-end">
        <span className={quiet ? "sr-only" : "sessions-summary"} role="status">{summary}</span>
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
          size="sm"
          ariaLabel={labels.sessionsLayout}
          value={layout}
          onChange={onLayout}
          options={[
            { value: "list", title: labels.sessionsList, label: <><Icon name="list" size={13} /><span>{labels.sessionsList}</span></> },
            { value: "board", title: labels.sessionsBoard, label: <><Icon name="board" size={13} /><span>{labels.sessionsBoard}</span></> },
          ]}
        />
      </div>
    </div>
  );
}

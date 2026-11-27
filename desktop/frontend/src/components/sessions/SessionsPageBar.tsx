/*
 * All Sessions' page bar (module-2-agents DESIGN §3.1): search and sort on the left, the count and the
 * List | Board switch on the right. The bar works while the sessions load.
 */
import { useRef } from "react";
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
  text: string;
  sort: SessionsSort;
  layout: SessionsLayout;
  /** The count or state line: "12 sessions", "Showing the latest 5000". */
  summary: string;
  labels: AppCopy;
  /** `composing` is true while an input method is composing: the text is not a query yet. */
  onText: (text: string, composing: boolean) => void;
  onSort: (sort: SessionsSort) => void;
  onLayout: (layout: SessionsLayout) => void;
};

export function SessionsPageBar({ text, sort, layout, summary, labels, onText, onSort, onLayout }: Props) {
  const composing = useRef(false);
  const chord = keysFor("sessions.search")[0];
  return (
    <div className="page-bar sessions-bar">
      <div className="page-bar-lead">
        <label className="search-field sessions-search" role="search">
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
            <button type="button" className="sessions-search-clear" aria-label={labels.clearFilter} onClick={() => onText("", false)}>
              <Icon name="close" size={12} />
            </button>
          ) : chord && <kbd className="sessions-search-key" aria-hidden>{chordLabel(chord)}</kbd>}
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
      </div>
      <div className="page-bar-actions">
        {/* Hidden by a container query on a narrow page; the folder counts in the sidebar say the same. */}
        <span className="sessions-summary" role="status">{summary}</span>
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

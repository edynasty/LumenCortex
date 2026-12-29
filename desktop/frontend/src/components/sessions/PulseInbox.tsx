/*
 * The inbox (module-2-agents DESIGN §5): the list behind a Focus Pulse badge. Everything that needs you,
 * in the Pulse's order, each row the home page's row; a session stopped at a workflow gate can be
 * approved here. A row opens its session in its workspace; the footer opens the "Needs you" folder.
 * It hangs from the badge, inside the window; Escape, a press outside or the focus leaving close it, and
 * Escape gives the focus back to the badge.
 */
import { useContext, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { HarnessRegistryContext } from "../../app/hooks/useHarness";
import { createPortal } from "react-dom";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { useNow } from "../../lib/use-now";
import { Icon } from "../primitives/Icon";
import { useLightDismiss } from "../primitives/useLightDismiss";
import { NeedsYouRow } from "./NeedsYouRow";
import { sessionRowView } from "./session-row-view";
import type { SessionEntry } from "./sessions-model";
import { moveRowFocus } from "./SessionsList";
import type { GateApprovals } from "./useGateApprovals";
import { useKeepRowFocus } from "./useKeepRowFocus";
import "./pulse-inbox.css";

export type PulseInboxProps = {
  /** The badge button that opened it: the list hangs from it, and Escape returns to it. */
  anchor: HTMLElement;
  entries: readonly SessionEntry[];
  /** Every session's title by id, for a child's "In <parent>". */
  titles: ReadonlyMap<string, string>;
  workspace: string;
  labels: AppCopy;
  locale: Locale;
  gates: GateApprovals;
  onOpen: (sessionId: string) => void;
  onShowAll: () => void;
  onClose: () => void;
  /** Where Escape puts the focus back: the badge, or the switch when the badge has gone. */
  returnFocus: () => void;
};

const MARGIN = 8;
const WIDTH = 400;

export function PulseInbox({ anchor, entries, titles, workspace, labels, locale, gates, onOpen, onShowAll, onClose, returnFocus }: PulseInboxProps) {
  const ref = useRef<HTMLDivElement>(null);
  const [at, setAt] = useState<{ left: number; top: number } | null>(null);
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  const now = useNow(30_000);
  const harnesses = useContext(HarnessRegistryContext);

  // Placed from the badge while it is there; once everything is handled the badge goes and the list
  // stays where it was.
  useLayoutEffect(() => {
    const place = () => {
      if (!anchor.isConnected) return;
      const rect = anchor.getBoundingClientRect();
      const width = Math.min(WIDTH, window.innerWidth - 2 * MARGIN);
      setAt({ left: Math.max(MARGIN, Math.min(rect.left - MARGIN, window.innerWidth - width - MARGIN)), top: rect.bottom + 6 });
    };
    place();
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  }, [anchor]);

  const placed = at !== null;
  useLayoutEffect(() => {
    if (placed) focusRow(ref.current, 0);
  }, [placed]);

  useLightDismiss(true, (node) => Boolean(ref.current?.contains(node)) || anchor.contains(node), () => closeRef.current());

  const dismiss = () => {
    closeRef.current();
    // After the close has unmounted the list and its light-dismiss listener (as AllTabsPopover does).
    requestAnimationFrame(returnFocus);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== "Escape" || event.nativeEvent.isComposing) return;
    event.preventDefault();
    event.stopPropagation();
    dismiss();
  };
  // A row that leaves while it holds the focus (approved, or handled elsewhere) hands it to the row now
  // in its place, or the footer: the focus never falls out of the list to the page.
  const keepFocus = useKeepRowFocus(ref, ".brief-row", ".pulse-inbox-all");
  const open = (sessionId: string) => {
    closeRef.current();
    onOpen(sessionId);
  };

  return createPortal(
    <div
      ref={ref}
      role="dialog"
      aria-label={labels.attentionThreads}
      className="popover is-fixed-menu pulse-inbox"
      style={{ left: at?.left ?? 0, top: at?.top ?? 0, visibility: placed ? undefined : "hidden" }}
      onKeyDown={onKeyDown}
      {...keepFocus}
    >
      <header className="pulse-inbox-head">
        <h2 className="pulse-inbox-title">{labels.attentionThreads}</h2>
        <span className="pulse-inbox-count">{entries.length}</span>
      </header>
      {entries.length === 0
        ? <p className="popover-empty" role="status">{labels.inboxEmpty}</p>
        : (
          <ul className="pulse-inbox-rows" onKeyDown={(event: KeyboardEvent<HTMLElement>) => moveRowFocus(event, ".brief-row")}>
            {entries.map((entry) => (
              <NeedsYouRow
                key={entry.session.id}
                row={sessionRowView(entry, { workspace, labels, locale, now, titles, harnesses, agentLabel: () => "" })}
                gates={gates}
                labels={labels}
                onOpen={open}
              />
            ))}
          </ul>
        )}
      <footer className="pulse-inbox-foot">
        <button
          type="button"
          className="pulse-inbox-all"
          onClick={() => {
            closeRef.current();
            onShowAll();
          }}
        >
          {labels.inboxShowAll}
          <Icon name="forward" size={12} />
        </button>
      </footer>
    </div>,
    document.body,
  );
}

/** The row at `index` (clamped), or the footer when the list is empty. */
function focusRow(list: HTMLElement | null, index: number) {
  if (!list) return;
  const rows = [...list.querySelectorAll<HTMLElement>(".brief-row")];
  const target = rows[Math.min(index, rows.length - 1)] ?? list.querySelector<HTMLElement>(".pulse-inbox-all");
  target?.focus();
}

/*
 * The app's notice toast (module-2-agents DESIGN §3.8): what an action did, with at most one action
 * (Undo). It belongs to the app, not to a page, so it outlives a page switch. It closes by itself after
 * NOTICE_MS; the pointer over it or the focus in it holds it open (WCAG 2.2.1). Esc closes it while it
 * has the focus, and the focus goes back where it came from.
 */
import { useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import { usePresence } from "../components/primitives/usePresence";

export type AppNotice = {
  text: string;
  action?: { label: string; run: () => void };
  /** Work still going (an Undo's progress): no timer, no action, and nothing announced until it ends. */
  busy?: boolean;
};

export const NOTICE_MS = 8000;

type Props = {
  notice: AppNotice | null;
  closeLabel: string;
  onDismiss: () => void;
};

export function NoticeToast({ notice, closeLabel, onDismiss }: Props) {
  // The toast keeps its last notice while it plays its exit.
  const { present, state } = usePresence(Boolean(notice));
  const last = useRef(notice);
  if (notice) last.current = notice;
  const shown = notice ?? last.current;
  return (
    <>
      {/* Mounted before any notice, so the first one is announced; progress is not, only the result. */}
      <div className="sr-only" role="status">{notice && !notice.busy ? notice.text : ""}</div>
      {present && shown && <NoticeCard live={notice} shown={shown} state={state} closeLabel={closeLabel} onDismiss={onDismiss} />}
    </>
  );
}

/** One showing of the toast: the hover and focus that hold it open start over with each one. */
function NoticeCard({ live, shown, state, closeLabel, onDismiss }: {
  live: AppNotice | null;
  shown: AppNotice;
  state: "open" | "closed";
  closeLabel: string;
  onDismiss: () => void;
}) {
  const root = useRef<HTMLDivElement>(null);
  const returnTo = useRef<HTMLElement | null>(null);
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  // The app re-renders on every streamed event; the timer must not restart with each new callback.
  const dismiss = useRef(onDismiss);
  dismiss.current = onDismiss;

  useEffect(() => {
    if (!live || live.busy || hovered || focused) return;
    const timer = window.setTimeout(() => dismiss.current(), NOTICE_MS);
    return () => window.clearTimeout(timer);
  }, [live, hovered, focused]);

  // Before the toast's buttons go away under the focus, hand it back to where it came from.
  const releaseFocus = () => {
    if (!root.current?.contains(document.activeElement)) return;
    const target = returnTo.current;
    if (target?.isConnected) target.focus();
    else (document.activeElement as HTMLElement | null)?.blur();
  };
  const close = () => {
    releaseFocus();
    onDismiss();
  };

  return (
    <div
      ref={root}
      className="notice-toast"
      data-state={state}
      {...(live ? {} : { inert: "" })}
      onPointerEnter={() => setHovered(true)}
      onPointerLeave={() => setHovered(false)}
      onFocus={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) returnTo.current = event.relatedTarget as HTMLElement | null;
        setFocused(true);
      }}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setFocused(false);
      }}
      onKeyDown={(event) => {
        if (event.key !== "Escape") return;
        event.preventDefault();
        event.stopPropagation();
        close();
      }}
    >
      <span className="notice-toast-text">{shown.text}</span>
      {shown.action && !shown.busy && (
        <button
          className="notice-toast-action"
          type="button"
          onClick={() => {
            releaseFocus();
            shown.action?.run();
          }}
        >
          {shown.action.label}
        </button>
      )}
      <button className="notice-toast-close" type="button" onClick={close} aria-label={closeLabel}>
        <X size={14} strokeWidth={1.7} aria-hidden />
      </button>
    </div>
  );
}

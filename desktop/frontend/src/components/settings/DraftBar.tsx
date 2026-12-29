/*
 * The save bar of every settings editor (docs/desktop-2.0/module-1-shell/DESIGN.md §7.4): the draft's
 * state on the left (unsaved, invalid with the reason, saving, saved with when it applies) and its
 * actions on the right. It is there only while there is something to say, and floats at the bottom of the
 * scroll area while the editor runs past it; a form that closes with its bar always shows it. A pending
 * switch to another target replaces the row with the question.
 */
import { useEffect, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { usePresence } from "../primitives/usePresence";
import type { PendingSwitch } from "./draft-store";
import "./draft-bar.css";

export type DraftBarLabels = Pick<AppCopy,
  | "draftUnsaved" | "draftSaving" | "draftSaved" | "draftDiscard"
  | "draftSwitchPrompt" | "draftDiscardAndSwitch" | "draftKeepEditing" | "save" | "cancel"
>;

/** The bar's labels out of the app copy. */
export function draftBarLabels(labels: AppCopy): DraftBarLabels {
  return {
    draftUnsaved: labels.draftUnsaved,
    draftSaving: labels.draftSaving,
    draftSaved: labels.draftSaved,
    draftDiscard: labels.draftDiscard,
    draftSwitchPrompt: labels.draftSwitchPrompt,
    draftDiscardAndSwitch: labels.draftDiscardAndSwitch,
    draftKeepEditing: labels.draftKeepEditing,
    save: labels.save,
    cancel: labels.cancel,
  };
}

/** How long "Saved · when it applies" stays after a save. */
export const SAVED_NOTE_MS = 4000;

type Props = {
  labels: DraftBarLabels;
  dirty: boolean;
  saving: boolean;
  /** Why the draft cannot be saved; shown while it is dirty, and Save stays disabled. */
  invalid?: string;
  /** When a saved change takes effect, read at the moment Save is pressed. */
  effect: string;
  /** A form that closes with its bar (provider, model): "Cancel", always available. */
  closes?: boolean;
  /** Resolves true when Core took the change. */
  onSave: () => Promise<boolean>;
  onDiscard: () => void;
  pending?: PendingSwitch | null;
};

export function DraftBar({
  labels, dirty, saving, invalid, effect, closes, onSave, onDiscard, pending,
}: Props) {
  const [savedNote, setSavedNote] = useState<string | null>(null);
  useEffect(() => {
    if (!savedNote) return;
    const timer = window.setTimeout(() => setSavedNote(null), SAVED_NOTE_MS);
    return () => window.clearTimeout(timer);
  }, [savedNote]);
  // A new edit replaces the note.
  useEffect(() => {
    if (dirty) setSavedNote(null);
  }, [dirty]);

  const { present, state } = usePresence(closes || dirty || saving || savedNote !== null);

  // The question may come from a click far from this bar (a list row, the scope switch): it is brought
  // into view and takes the focus on the safe answer; once answered, the focus goes back to what asked.
  const askRef = useRef<HTMLDivElement>(null);
  const asking = Boolean(pending);
  useEffect(() => {
    if (!asking) return;
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const bar = askRef.current;
    bar?.scrollIntoView?.({ block: "nearest" });
    bar?.querySelector<HTMLButtonElement>("button")?.focus({ preventScroll: true });
    return () => {
      const lost = !document.activeElement || document.activeElement === document.body;
      if (lost && previous?.isConnected) previous.focus({ preventScroll: true });
    };
  }, [asking]);

  async function save() {
    const note = effect;
    if (await onSave()) setSavedNote(note);
  }

  if (pending) {
    return (
      <div ref={askRef} className="draft-bar is-asking" role="alert">
        <span className="draft-bar-status">
          <Icon name="failed" size={13} className="draft-bar-warn" />
          <span>{labels.draftSwitchPrompt}</span>
        </span>
        <span className="draft-bar-actions">
          <Button size="sm" variant="ghost" onClick={pending.onCancel}>{labels.draftKeepEditing}</Button>
          <Button size="sm" variant="primary" onClick={pending.onConfirm}>{labels.draftDiscardAndSwitch}</Button>
        </span>
      </div>
    );
  }

  if (!present) return null;
  const problem = dirty && !saving ? invalid : undefined;
  return (
    <div className={`draft-bar${dirty ? " is-dirty" : ""}${closes ? " is-footer" : ""}`} data-state={state}>
      <span className="draft-bar-status" role="status">
        {saving ? (
          <span key="saving" className="draft-bar-text">{labels.draftSaving}</span>
        ) : problem ? (
          <span key="invalid" className="draft-bar-text is-invalid">
            <Icon name="failed" size={13} className="draft-bar-warn" />
            {problem}
          </span>
        ) : dirty ? (
          <span key="dirty" className="draft-bar-text">
            <span className="draft-bar-dot" aria-hidden="true" />
            {labels.draftUnsaved}
          </span>
        ) : savedNote ? (
          <span key="saved" className="draft-bar-text is-saved">
            <Icon name="verified" size={13} />
            {labels.draftSaved} · {savedNote}
          </span>
        ) : null}
      </span>
      <span className="draft-bar-actions">
        {(closes || dirty || saving) && (
          <>
            <Button size="sm" variant="ghost" disabled={saving || (!closes && !dirty)} onClick={onDiscard}>
              {closes ? labels.cancel : labels.draftDiscard}
            </Button>
            <Button size="sm" variant="primary" disabled={saving || !dirty || Boolean(invalid)} onClick={() => void save()}>
              {labels.save}
            </Button>
          </>
        )}
      </span>
    </div>
  );
}

import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { TaskNote } from "../../types";
import { Icon } from "../primitives/Icon";
import { PathLabel } from "../primitives/PathLabel";
import { fileItem, type NoteFreshness } from "./context-page-types";

/**
 * A thread's notes, the newest first: who wrote it, its text, the files it cites, and Forget, which
 * removes it through Core as the user. Only Core's own read calls a note stale; before that read, or
 * when it failed, nothing is said.
 */
export function NoteSection({ notes, freshness, labels, onSelectItem, onForgetNote }: {
  notes: readonly TaskNote[];
  freshness?: NoteFreshness;
  labels: AppCopy;
  onSelectItem: (id: string) => void;
  onForgetNote: (noteId: string) => Promise<void>;
}) {
  const [busy, setBusy] = useState<string | null>(null);
  if (notes.length === 0) return <p className="context-quiet">{labels.contextNoNotes}</p>;

  const forget = async (id: string) => {
    setBusy(id);
    await onForgetNote(id);
    setBusy(null);
  };

  return (
    <ul className="context-notes">
      {[...notes].reverse().map((note) => {
        const fresh = freshness?.notes[note.id];
        return (
          <li key={note.id}>
            <p className="context-note-head">
              <span>{note.by === "user" ? labels.taskNoteByUser : labels.taskNoteByAgent}</span>
              {fresh?.stale && <span className="context-stale">{labels.contextNoteStale}</span>}
              <button type="button" className="link-btn" disabled={busy === note.id} onClick={() => void forget(note.id)}>{labels.contextNoteForget}</button>
            </p>
            <p className="context-note-text">{note.text}</p>
            {note.cites?.map((cite) => {
              const stale = fresh?.cites?.some((view) => view.path === cite.path && view.stale === true) === true;
              return (
                <button key={cite.path} type="button" className="cite-row" onClick={() => onSelectItem(fileItem(cite.path))}>
                  <Icon name="file" size={13} />
                  <span className="cite-target"><PathLabel path={cite.path} /></span>
                  {stale && <span className="context-stale">{labels.contextNoteCiteStale}</span>}
                </button>
              );
            })}
          </li>
        );
      })}
    </ul>
  );
}

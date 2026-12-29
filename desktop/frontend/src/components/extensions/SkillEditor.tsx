import type { ReactNode } from "react";
import type { Skill } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import type { SkillLabels } from "./extensions-types";
import type { SkillForm } from "./useSkillsController";

type Props = {
  labels: SkillLabels;
  /** The skill the view selected; null while creating a new one. */
  selected: Skill | null;
  /** The selected row is a shadowed duplicate or a broken link: details only, no body or actions. */
  blocked: boolean;
  trusted: boolean;
  /** The id (a new skill only) and the body: the draft while there is one, else Core's. */
  form: SkillForm;
  /** The body is still loading: the field stays read-only so nothing is typed over a placeholder. */
  loading: boolean;
  busy: boolean;
  /** Core writes this skill: LumenCortex's own root, not a link. */
  editable: boolean;
  onForm: (updater: (current: SkillForm) => SkillForm) => void;
  onCopy: () => void;
  /** The save bar of an editable or new skill. */
  bar: ReactNode;
};

/**
 * An open skill: what holds for it, its id and its text. A foreign or linked skill is read-only here: it
 * can be switched and copied into the LumenCortex root, never edited or deleted (ADR-0015 D2).
 */
export function SkillEditor({ labels, selected, blocked, trusted, form, loading, busy, editable, onForm, onCopy, bar }: Props) {
  if (selected && blocked) {
    return (
      <p className="extensions-note is-error" role="alert">
        <Icon name="failed" size={13} />
        <span>
          {selected.error ? labels.brokenNote : labels.shadowedNote}
          {!selected.error && <span className="mono skill-note-detail">{`${labels.shadowedBy} ${selected.shadowedBy}`}</span>}
        </span>
      </p>
    );
  }
  const readOnlyBody = Boolean(selected && !editable) || loading;
  return (
    <>
      {selected?.scope === "project" && !trusted && (
        <p className="extensions-note" role="note"><Icon name="lock" size={13} /><span>{labels.notLoaded}</span></p>
      )}
      <label className="field">
        <span className="field-label">{labels.id}</span>
        <input
          className="input mono"
          value={selected?.id ?? form.id}
          disabled={Boolean(selected)}
          onChange={(event) => {
            const id = event.target.value;
            onForm((current) => ({ ...current, id }));
          }}
          placeholder="java-backend"
        />
      </label>
      <label className="field">
        <span className="field-label">{labels.content}</span>
        <textarea
          className="input extensions-content"
          value={form.content}
          readOnly={readOnlyBody}
          aria-busy={loading || undefined}
          onChange={(event) => {
            const content = event.target.value;
            onForm((current) => ({ ...current, content }));
          }}
          spellCheck={false}
        />
      </label>
      {selected && !editable ? (
        <div className="extensions-foreign">
          <span>{selected.readOnly && labels.readOnlyNote}</span>
          <Button size="sm" disabled={busy || loading || !form.content.trim()} onClick={onCopy}>{labels.saveAsCopy}</Button>
        </div>
      ) : bar}
    </>
  );
}

/** Both questions a skill can raise: shadowing a foreign one with a copy, and deleting one's own. */
export function SkillDialogs({ labels, busy, copyOpen, deleteOpen, onCopyOpen, onDeleteOpen, onSaveAsCopy, onDelete }: {
  labels: SkillLabels;
  busy: boolean;
  copyOpen: boolean;
  deleteOpen: boolean;
  onCopyOpen: (open: boolean) => void;
  onDeleteOpen: (open: boolean) => void;
  onSaveAsCopy: () => void;
  onDelete: () => void;
}) {
  return (
    <>
      <Dialog
        open={copyOpen}
        title={labels.saveAsCopyTitle}
        description={labels.saveAsCopyBody}
        closeLabel={labels.cancel}
        onOpenChange={onCopyOpen}
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => onCopyOpen(false)}>{labels.cancel}</Button>
            <Button variant="primary" size="sm" disabled={busy} onClick={onSaveAsCopy}>{labels.saveAsCopy}</Button>
          </>
        }
      />
      <Dialog
        open={deleteOpen}
        title={labels.deleteTitle}
        description={labels.deleteBody}
        closeLabel={labels.cancel}
        onOpenChange={onDeleteOpen}
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => onDeleteOpen(false)}>{labels.cancel}</Button>
            <Button variant="danger" size="sm" disabled={busy} onClick={onDelete}>{labels.delete}</Button>
          </>
        }
      />
    </>
  );
}

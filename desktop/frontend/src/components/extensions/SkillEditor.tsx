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
  enabled: boolean;
  /** Core writes this skill: LumenCortex's own root, not a link. */
  editable: boolean;
  canToggle: boolean;
  deleteOpen: boolean;
  copyOpen: boolean;
  onForm: (updater: (current: SkillForm) => SkillForm) => void;
  onToggle: () => void;
  onDeleteOpen: (open: boolean) => void;
  onCopyOpen: (open: boolean) => void;
  /** The save bar of an editable or new skill. */
  bar: ReactNode;
  onSaveAsCopy: () => void;
  onDelete: () => void;
};

/**
 * Detail column: where the skill comes from (path, root, resolved link), its enablement, and the
 * body. A foreign or linked skill is read-only here — it can be toggled and copied into the
 * LumenCortex root, never edited or deleted (ADR-0015 D2).
 */
export function SkillEditor({
  labels,
  selected,
  blocked,
  trusted,
  form,
  loading,
  busy,
  enabled,
  editable,
  canToggle,
  deleteOpen,
  copyOpen,
  onForm,
  onToggle,
  onDeleteOpen,
  onCopyOpen,
  bar,
  onSaveAsCopy,
  onDelete,
}: Props) {
  const readOnlyBody = Boolean(selected && !editable) || loading;

  return (
    <div className="extensions-editor">
      <div className="extensions-editor-head">
        <div className="extensions-editor-id">
          <strong>{selected?.name || selected?.id || labels.add}</strong>
          <span className="mono">{selected ? selected.id : labels.content}</span>
        </div>
        {selected && !blocked && (
          <div className="extensions-editor-actions">
            <Button
              variant="secondary"
              size="sm"
              disabled={busy || !canToggle}
              title={canToggle ? undefined : labels.shadowedBy}
              onClick={onToggle}
            >
              {enabled ? labels.enabled : labels.disabled}
            </Button>
            {editable && (
              <Button
                variant="ghost"
                size="sm"
                className="is-danger"
                aria-label={labels.delete}
                title={labels.delete}
                disabled={busy}
                onClick={() => onDeleteOpen(true)}
              >
                <Icon name="delete" size={13} />
              </Button>
            )}
          </div>
        )}
      </div>

      {selected?.description && <p className="skill-description">{selected.description}</p>}

      {selected && blocked && (
        <p className="extensions-note is-error" role="alert">
          <Icon name="failed" size={13} />
          <span>
            {selected.error ? labels.brokenNote : labels.shadowedNote}
            <span className="mono skill-note-detail">{selected.error ?? `${labels.shadowedBy} ${selected.shadowedBy}`}</span>
          </span>
        </p>
      )}

      {selected && (
        <dl className="extensions-stats skill-paths">
          <div>
            <dt>{labels.path}</dt>
            <dd className="mono">{selected.path}</dd>
          </div>
          <div>
            <dt>{labels.root}</dt>
            <dd className="mono">{selected.root}</dd>
          </div>
          {selected.realPath && (
            <div>
              <dt>{labels.realPath}</dt>
              <dd className="mono">{selected.realPath}</dd>
            </div>
          )}
        </dl>
      )}

      {selected?.readOnly && !blocked && (
        <p className="extensions-note" role="note">
          <Icon name="lock" size={13} />
          <span>{labels.readOnlyNote}</span>
        </p>
      )}

      {selected?.scope === "project" && !trusted && (
        <p className="extensions-note" role="note">
          <Icon name="lock" size={13} />
          <span>{labels.notLoaded}</span>
        </p>
      )}

      {!blocked && (
        <div className="form-grid">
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
          <label className="field span-2">
            <span className="field-label">{labels.content}</span>
            <textarea
              className={`input extensions-content ${readOnlyBody ? "is-readonly" : ""}`.trim()}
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
        </div>
      )}

      {!blocked && (selected && !editable ? (
        <footer className="editor-actions">
          <Button variant="primary" size="sm" disabled={busy || loading || !form.content.trim()} onClick={() => onCopyOpen(true)}>
            {labels.saveAsCopy}
          </Button>
        </footer>
      ) : bar)}

      <Dialog
        open={copyOpen}
        title={labels.saveAsCopyTitle}
        description={labels.saveAsCopyBody}
        closeLabel={labels.cancel}
        onOpenChange={onCopyOpen}
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => onCopyOpen(false)}>
              {labels.cancel}
            </Button>
            <Button variant="primary" size="sm" disabled={busy} onClick={onSaveAsCopy}>
              {labels.saveAsCopy}
            </Button>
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
            <Button variant="secondary" size="sm" onClick={() => onDeleteOpen(false)}>
              {labels.cancel}
            </Button>
            <Button variant="danger" size="sm" disabled={busy} onClick={onDelete}>
              {labels.delete}
            </Button>
          </>
        }
      />
    </div>
  );
}

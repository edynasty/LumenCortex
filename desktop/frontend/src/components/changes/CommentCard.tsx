import { useEffect, useRef } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { ChangesCopy } from "./changes-copy";
import type { Anchor, Comment, Place } from "./comments";

/** "Lines 12–14", or the old side's numbers for lines that were removed. */
export function linesOf(anchor: Anchor, copy: ChangesCopy, place?: Place): string {
  const { start, end } = place?.state === "here" ? place : anchor;
  return anchor.side === "old" ? copy.oldLine(start, end) : copy.line(start, end);
}

export function CommentCard({ comment, place, copy, onEdit, onRemove }: {
  comment: Comment;
  place: Place;
  copy: ChangesCopy;
  onEdit: (id: string) => void;
  onRemove: (id: string) => void;
}) {
  return (
    <article className="diff-comment" data-comment={comment.id}>
      <header>
        <span>{linesOf(comment.anchor, copy, place)}</span>
        {place.state === "gone" && <span className="diff-comment-gone" title={copy.goneHint}>{copy.gone}</span>}
        <span className="diff-comment-actions">
          <IconButton size="sm" label={copy.editComment} icon={<Icon name="dirty" size={12} />} onClick={() => onEdit(comment.id)} />
          <IconButton size="sm" label={copy.removeComment} icon={<Icon name="delete" size={12} />} onClick={() => onRemove(comment.id)} />
        </span>
      </header>
      <p>{comment.text}</p>
    </article>
  );
}

/** The box a comment is written in. ⌘Enter adds it, Escape closes the box and keeps its words for next time. */
export function CommentBox({ anchor, text, editing, labels, copy, onText, onSave, onCancel }: {
  anchor: Anchor;
  text: string;
  editing: boolean;
  labels: AppCopy;
  copy: ChangesCopy;
  onText: (text: string) => void;
  onSave: () => void;
  onCancel: () => void;
}) {
  const box = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    const area = box.current;
    if (!area) return;
    area.focus({ preventScroll: true });
    area.setSelectionRange(area.value.length, area.value.length);
    area.closest(".diff-under")?.scrollIntoView?.({ block: "nearest" });
  }, [anchor]);
  return (
    <div
      className="diff-comment is-draft"
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing) return;
        if (event.key === "Escape") onCancel();
        else if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) onSave();
        else return;
        event.preventDefault();
        event.stopPropagation();
      }}
    >
      <textarea
        ref={box}
        rows={Math.min(8, Math.max(2, text.split("\n").length))}
        value={text}
        placeholder={copy.commentPlaceholder}
        aria-label={copy.commentOn(linesOf(anchor, copy))}
        onChange={(event) => onText(event.target.value)}
      />
      <footer>
        <span className="diff-comment-where">{linesOf(anchor, copy)}</span>
        <Button size="sm" variant="ghost" onClick={onCancel}>{labels.cancel}</Button>
        <Button size="sm" variant="primary" disabled={!text.trim()} onClick={onSave}>
          {editing ? copy.saveComment : copy.addComment}
          <kbd className="diff-key">⌘↵</kbd>
        </Button>
      </footer>
    </div>
  );
}

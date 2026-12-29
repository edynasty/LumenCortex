import { useId, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { ChangesCopy } from "./changes-copy";
import { linesOf } from "./CommentCard";
import type { Comment, Place } from "./comments";

type Props = {
  comments: readonly { comment: Comment; place: Place }[];
  note: string;
  /** Why nothing can be sent now; empty when it can. */
  blocked: string;
  sending: boolean;
  /** What Core or the shell answered when it did not take the instruction. */
  notice: string;
  labels: AppCopy;
  copy: ChangesCopy;
  onNote: (note: string) => void;
  onSend: () => void;
  onShow: (comment: Comment) => void;
  onRemove: (id: string) => void;
};

/** What was written so far, and the one place it is sent from. */
export function ReviewBar({ comments, note, blocked, sending, notice, labels, copy, onNote, onSend, onShow, onRemove }: Props) {
  const listId = useId();
  const [open, setOpen] = useState(false);
  const empty = comments.length === 0 && !note.trim();
  return (
    <div className="review-bar">
      <Fold open={open && comments.length > 0} id={listId}>
        <ul className="review-bar-list">
          {comments.map(({ comment, place }) => (
            <li key={comment.id}>
              <button type="button" onClick={() => onShow(comment)}>
                <span className="review-bar-where">{comment.anchor.path.slice(comment.anchor.path.lastIndexOf("/") + 1)} · {linesOf(comment.anchor, copy, place)}</span>
                {place.state === "gone" && <span className="diff-comment-gone" title={copy.goneHint}>{copy.gone}</span>}
                <span className="review-bar-text">{comment.text}</span>
              </button>
              <IconButton size="sm" label={copy.removeComment} icon={<Icon name="close" size={12} />} onClick={() => onRemove(comment.id)} />
            </li>
          ))}
        </ul>
      </Fold>
      <div className="review-bar-row">
        {comments.length > 0 && (
          <button type="button" className="review-bar-count" aria-expanded={open} aria-controls={listId} onClick={() => setOpen(!open)}>
            <Icon name="expand" size={12} />
            {copy.comments(comments.length)}
          </button>
        )}
        <textarea
          rows={Math.min(5, note.split("\n").length)}
          value={note}
          placeholder={copy.notePlaceholder}
          aria-label={labels.reviewInstruction}
          onChange={(event) => onNote(event.target.value)}
          onKeyDown={(event) => {
            if (event.key !== "Enter" || !(event.metaKey || event.ctrlKey) || event.nativeEvent.isComposing) return;
            event.preventDefault();
            event.stopPropagation();
            onSend();
          }}
        />
        <Button variant="primary" size="sm" disabled={empty || sending || Boolean(blocked)} title={blocked || "⌘↵"} onClick={onSend}>{labels.sendToAgent}</Button>
      </div>
      {notice && <p className="review-bar-notice" role="alert">{notice}</p>}
    </div>
  );
}

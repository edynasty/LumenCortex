import { useEffect, useMemo, useRef, useState } from "react";
import type { ReviewInstructionOutcome } from "../../app/hooks/useAgentActions";
import type { ChangesCopy } from "./changes-copy";
import type { ChangedFile } from "./changes-loader";
import { composeInstruction, instructionSubject, placeOf, type Comment, type Place } from "./comments";
import { hunksOf, unfoldedOf } from "./file-view";
import { clearSent, reviewOf, updateReview, type ThreadReview } from "./review-store";

export type SendInstruction = (path: string, instruction: string) => Promise<ReviewInstructionOutcome | void> | void;

/** The collected comments with where each stands now, and sending them as one instruction. */
export function useReviewSend({ reviewKey, review, files, listed, copy, onSendInstruction }: {
  /** Whose review it is in the store. */
  reviewKey: string;
  review: ThreadReview;
  files: readonly ChangedFile[];
  /** The file list has been read: a file missing from it has no change any more. */
  listed: boolean;
  copy: ChangesCopy;
  onSendInstruction?: SendInstruction;
}) {
  const [sending, setSending] = useState(false);
  const [notice, setNotice] = useState("");
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  const placed = useMemo(() => review.comments.map((comment): { comment: Comment; place: Place } => {
    const file = files.find((item) => item.path === comment.anchor.path);
    if (!file) return { comment, place: { state: listed ? "gone" : "folded" } };
    if (file.state !== "text") return { comment, place: { state: "folded" } };
    return { comment, place: placeOf(comment.anchor, hunksOf(file), unfoldedOf(file)) };
  }), [review.comments, files, listed]);

  async function send() {
    const sent = reviewOf(reviewKey);
    if (sending || !onSendInstruction || (sent.comments.length === 0 && !sent.note.trim())) return;
    setSending(true);
    setNotice("");
    try {
      const outcome = await onSendInstruction(instructionSubject(sent.comments.map((comment) => comment.anchor.path)), composeInstruction(sent.note, placed, copy));
      if (outcome?.status === "sent") updateReview(reviewKey, clearSent(sent));
      else if (mounted.current) setNotice(outcome?.reason || copy.notSent);
    } finally {
      if (mounted.current) setSending(false);
    }
  }

  return { placed, sending, notice, clearNotice: () => setNotice(""), send };
}

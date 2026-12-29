/*
 * What a person has written and ticked off while reading a thread's changes: comments, the box they are
 * writing in, the general remark, the files they have viewed. In memory, by thread, so it outlives the
 * panel; nothing of it is sent until they send it.
 */
import { useCallback, useSyncExternalStore } from "react";
import type { Anchor, Comment } from "./comments";

export type Draft = {
  anchor: Anchor;
  text: string;
  /** The comment being edited; absent for a new one. */
  id?: string;
};

export type ThreadReview = {
  comments: readonly Comment[];
  draft?: Draft;
  /** A box closed with words in it: opened again on the same lines, it has them back. */
  parked?: Draft;
  note: string;
  /** Files ticked off, each with the fingerprint of the change that was read. */
  viewed: ReadonlyMap<string, string>;
};

const EMPTY: ThreadReview = { comments: [], note: "", viewed: new Map() };
const MAX_THREADS = 64;
const threads = new Map<string, ThreadReview>();
const listeners = new Set<() => void>();

export const reviewOf = (thread: string): ThreadReview => threads.get(thread) ?? EMPTY;

export function updateReview(thread: string, change: (review: ThreadReview) => ThreadReview): void {
  const next = change(reviewOf(thread));
  threads.delete(thread);
  threads.set(thread, next);
  if (threads.size > MAX_THREADS) threads.delete(threads.keys().next().value as string);
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function useThreadReview(thread: string): ThreadReview {
  return useSyncExternalStore(subscribe, useCallback(() => reviewOf(thread), [thread]));
}

const sameLines = (a: Anchor, b: Anchor) => a.path === b.path && a.side === b.side && a.start === b.start && a.end === b.end;

let ids = 0;

export const openDraft = (anchor: Anchor) => (review: ThreadReview): ThreadReview => {
  if (review.draft && sameLines(review.draft.anchor, anchor)) return review;
  const left = review.draft?.text.trim() ? review.draft : review.parked;
  const back = left && !left.id && sameLines(left.anchor, anchor) ? left.text : "";
  return { ...review, draft: { anchor, text: back }, parked: left };
};

export const editComment = (id: string) => (review: ThreadReview): ThreadReview => {
  const comment = review.comments.find((item) => item.id === id);
  if (!comment) return review;
  const parked = review.draft?.text.trim() && !review.draft.id ? review.draft : review.parked;
  return { ...review, draft: { id, anchor: comment.anchor, text: comment.text }, parked };
};

export const closeDraft = (review: ThreadReview): ThreadReview => ({
  ...review,
  draft: undefined,
  parked: review.draft && !review.draft.id && review.draft.text.trim() ? review.draft : review.parked,
});

export const saveDraft = (review: ThreadReview): ThreadReview => {
  const { draft } = review;
  const text = draft?.text.trim();
  if (!draft || !text) return review;
  return {
    ...review,
    draft: undefined,
    parked: review.parked && sameLines(review.parked.anchor, draft.anchor) ? undefined : review.parked,
    comments: draft.id
      ? review.comments.map((comment) => (comment.id === draft.id ? { ...comment, text } : comment))
      : [...review.comments, { id: `c${++ids}`, anchor: draft.anchor, text }],
  };
};

export const removeComment = (id: string) => (review: ThreadReview): ThreadReview => ({
  ...review,
  comments: review.comments.filter((comment) => comment.id !== id),
  draft: review.draft?.id === id ? undefined : review.draft,
});

/** After Core took the instruction: what was in it goes, what was written meanwhile stays. */
export const clearSent = (sent: ThreadReview) => (review: ThreadReview): ThreadReview => ({
  ...review,
  comments: review.comments.filter((comment) => !sent.comments.includes(comment)),
  note: review.note === sent.note ? "" : review.note,
});

/** A cheap fingerprint of a change's text (FNV-1a). */
export function fingerprint(text: string): string {
  let hash = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 0x01000193);
  return `${text.length}:${(hash >>> 0).toString(36)}`;
}

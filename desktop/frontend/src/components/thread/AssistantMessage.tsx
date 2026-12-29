import { useContext, useState } from "react";
import { useLiveAnswer } from "../../app/hooks/useLiveReply";
import { useLiveReplyText } from "../../app/hooks/useLiveReplyText";
import type { Message } from "../../types";
import { CopyAction } from "./CopyAction";
import { Markdown } from "./Markdown";
import { useRemember, type RememberLabels, type RememberNote } from "./RememberAction";
import { ThreadCopyContext } from "./thread-copy";
import { Thought } from "./Thought";
import { messagePayload } from "./work-log";

export type AssistantLabels = { roleAssistant: string; messageThought: string; copy: string; copied: string } & RememberLabels;

export type AnswerSource =
  /** A row of the transcript; `attempt` names the live answer it was, when this window saw it written. */
  | { message: Message; attempt?: number; thoughtMs?: number }
  /** An answer that is not a row yet. */
  | { sessionId: string; attempt: number };

type Props = {
  source: AnswerSource;
  settled?: boolean;
  /** The run took the answer back: it is on its way out. */
  withdrawn?: boolean;
  onRemember?: RememberNote;
  labels: AssistantLabels;
};

/** Names a thought the same way before and after its answer is a row. */
export function thoughtId(sessionId: string, answer: { attempt?: number; seq?: number }): string {
  return answer.attempt === undefined ? `${sessionId}/${answer.seq}` : `${sessionId}/a${answer.attempt}`;
}

/**
 * An answer: while it is written, and as the row it becomes. Both are this one component under one key
 * (Transcript), so the row takes over in place: nothing is mounted anew, moves or fades in again.
 */
export function AssistantMessage({ source, settled = false, withdrawn = false, onRemember, labels }: Props) {
  const stored = "message" in source ? source.message : undefined;
  const sessionId = "message" in source ? source.message.sessionId : source.sessionId;
  const answer = useLiveAnswer(sessionId, stored ? undefined : source.attempt);
  const words = useContext(ThreadCopyContext);
  // An answer that was taken back is still drawn while it fades.
  const [last, setLast] = useState(answer);
  if (answer && answer !== last) setLast(answer);
  const live = stored ? undefined : answer ?? last;

  const content = stored ? messagePayload(stored.json).content : live?.text;
  const text = typeof content === "string" ? content : "";
  const done = Boolean(stored) || live?.seq !== undefined;
  const shown = useLiveReplyText(text, done, live?.caughtUp ?? 0);
  const thought = stored ? stored.displayThought : live?.thought;
  const thoughtMs = "message" in source ? source.thoughtMs : live?.thoughtMs;
  const remember = useRemember(stored ? text : "", onRemember, labels);
  const thinking = Boolean(live && !done && !live.text && !live.tool);
  if (!thought && !text) return null;
  return (
    <div className={`msg-assistant${settled ? " is-settled" : ""}${thought ? " has-thought" : ""}${withdrawn ? " is-withdrawn" : ""}`} aria-label={labels.roleAssistant} aria-busy={done ? undefined : true}>
      {thought && (
        <Thought
          id={thoughtId(sessionId, { attempt: source.attempt, seq: stored?.seq })}
          text={thought} live={thinking} ms={thoughtMs} label={labels.messageThought}
        />
      )}
      {text && <div className="msg-text"><Markdown text={shown} writing={!done} /></div>}
      {live?.truncated && <p className="msg-truncated">{words.truncated}</p>}
      {stored && text && (
        <div className="msg-actions">
          <CopyAction text={text} labels={labels} />
          {remember.button}
        </div>
      )}
      {remember.editor}
    </div>
  );
}

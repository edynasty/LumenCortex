import { memo, useContext, useEffect, useState, type ComponentProps, type ReactNode } from "react";
import { readReplies, useAnswerOutline } from "../../app/hooks/useLiveReply";
import type { AnswerOutline } from "../../lib/live-reply-store";
import type { Message } from "../../types";
import { AssistantMessage, thoughtId } from "./AssistantMessage";
import { MessageItem } from "./MessageItem";
import type { RememberNote } from "./RememberAction";
import type { Entry } from "./thread-entries";
import { ThreadCopyContext } from "./thread-copy";
import { WorkLog } from "./WorkLog";
import { messagePayload, type WorkCall } from "./work-log";

type Props = {
  sessionId: string;
  messages: readonly Message[];
  entries: readonly Entry[];
  /** The call the line at the end of the thread names; it enters the log when it is done. */
  current?: WorkCall;
  /** Rows up to here were on screen when the thread was opened: they stay still. */
  settledThrough: number;
  /** Older history is on screen, so the answer being written is not. */
  historical: boolean;
  /** Draws a row the thread presents itself (a task result). */
  renderRow?: (message: Message) => ReactNode | null;
  onRemember?: RememberNote;
  labels: ComponentProps<typeof MessageItem>["labels"];
};

const isAnswer = (message: Message) => (
  message.role === "assistant" && !message.withheld && !message.contentOmitted && !messagePayload(message.json).origin
);

/**
 * The rows of a thread and, after them, the answers that are not rows yet. An answer keeps its key when it
 * becomes a row, so the row goes on where the answer stood (AssistantMessage).
 */
export const Transcript = memo(function Transcript({ sessionId, messages, entries, current, settledThrough, historical, renderRow, onRemember, labels }: Props) {
  useContext(ThreadCopyContext); // a change of language draws the memoised rows again
  const outline = useAnswerOutline(historical ? "" : sessionId);
  const { landed, answers } = readReplies(sessionId);
  const last = messages.at(-1);
  const lastSeq = last?.seq ?? -1;
  // The row can arrive before the stream says that it is stored; then the last row is the answer.
  const early = answers.find((answer) => answer.seq === undefined && last && isAnswer(last) && last.seq > settledThrough && rowText(last).startsWith(answer.text.trim()));
  const attemptOf = (seq: number) => landed.find((answer) => answer.seq === seq)?.attempt ?? (early && seq === lastSeq ? early.attempt : undefined);
  const thoughtMs = (seq: number) => landed.find((answer) => answer.seq === seq)?.thoughtMs;

  const live = outline.filter((answer) => answer !== undefined && answer.attempt !== early?.attempt && (answer.seq === undefined || answer.seq > lastSeq));
  const leaving = useWithdrawn(live, (attempt) => attempt === early?.attempt || landed.some((answer) => answer.attempt === attempt));

  const rows = entries.map((entry) => {
    if (entry.kind === "work") {
      const items = current ? entry.items.filter((item) => item !== current) : entry.items;
      return (
        <WorkLog
          key={`work-${entry.seq}`}
          items={items} live={entry.live} settled={entry.seq <= settledThrough} labels={labels}
          thought={(seq) => ({ id: thoughtId(sessionId, { attempt: attemptOf(seq), seq }), ms: thoughtMs(seq) })}
        />
      );
    }
    const { message } = entry;
    const own = renderRow?.(message);
    if (own) return own;
    const settled = message.seq <= settledThrough;
    if (!isAnswer(message)) return <MessageItem key={`${message.seq}-${message.role}`} message={message} settled={settled} labels={labels} onRemember={onRemember} />;
    const attempt = attemptOf(message.seq);
    return (
      <AssistantMessage
        key={attempt === undefined ? `${message.seq}-${message.role}` : `answer-${attempt}`}
        source={{ message, attempt, thoughtMs: thoughtMs(message.seq) }}
        settled={settled} onRemember={onRemember} labels={labels}
      />
    );
  });
  const written = [...live, ...leaving].map(({ attempt }) => (
    <AssistantMessage key={`answer-${attempt}`} source={{ sessionId, attempt }} withdrawn={leaving.some((answer) => answer.attempt === attempt)} labels={labels} />
  ));
  return <>{[...rows, ...written]}</>;
});

function rowText(message: Message): string {
  const { content } = messagePayload(message.json);
  return typeof content === "string" ? content.trim() : "";
}

/** The answers that were on screen and are gone without having become a row: they fade out before they leave. */
function useWithdrawn(live: readonly AnswerOutline[], landed: (attempt: number) => boolean): readonly AnswerOutline[] {
  const [before, setBefore] = useState(live);
  const [gone, setGone] = useState<readonly AnswerOutline[]>([]);
  if (before.length !== live.length || before.some((answer, index) => answer.attempt !== live[index].attempt)) {
    setBefore(live);
    const missing = before.filter((answer) => !landed(answer.attempt) && !live.some((other) => other.attempt === answer.attempt));
    if (missing.length) setGone(missing);
  }
  useEffect(() => {
    if (!gone.length) return;
    const timer = window.setTimeout(() => setGone([]), 240);
    return () => window.clearTimeout(timer);
  }, [gone]);
  return gone.filter((answer) => !landed(answer.attempt) && !live.some((other) => other.attempt === answer.attempt));
}

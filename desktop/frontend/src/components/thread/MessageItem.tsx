import { memo } from "react";
import { splitQuotedText } from "../../app/hooks/useEditorSelectionQuotes";
import { copy as appCopy } from "../../lib/i18n/app-copy";
import { formatByteSize } from "../../lib/omp-import";
import { runtimeNotice, type RuntimeNoticeCopy } from "../../lib/runtime-notice";
import type { Message } from "../../types";
import { Icon } from "../primitives/Icon";
import { AssistantMessage, type AnswerSource, type AssistantLabels } from "./AssistantMessage";
import { CopyAction } from "./CopyAction";
import { Markdown } from "./Markdown";
import { useRemember, type RememberNote } from "./RememberAction";
import { WorkLog } from "./WorkLog";
import { answered, messagePayload } from "./work-log";

// A message keeps the header of the language it was sent in, whatever the window shows now.
const QUOTE_HEADERS = Object.values(appCopy).map((locale) => locale.quoteHeader);

type Labels = AssistantLabels & RuntimeNoticeCopy & {
  roleUser: string;
  roleSystem: string;
  runtimeNotice: string;
  messageWithheld: string;
  originTaskResult: string;
  /** A row larger than the Host's message bound arrives without its content. */
  messageOmitted: string;
  messageOmittedBody: (size: string) => string;
  showOutput: string;
  hideOutput: string;
  /** The folded excerpt section of a message sent with ⌘L quotes. */
  quotes: string;
};

type Props = {
  message: Message;
  labels: Labels;
  // Offered on the user's and the assistant's turns when the thread can take notes.
  onRemember?: RememberNote;
  /** Already there when the thread was drawn: history, so it does not rise in. */
  settled?: boolean;
};

/** One row of the transcript that stands on its own; an assistant's answer is drawn by AssistantMessage. */
export const MessageItem = memo(function MessageItem({ message, labels, onRemember, settled = false }: Props) {
  if (message.withheld || message.contentOmitted) return <OmittedMessage message={message} labels={labels} />;
  const payload = messagePayload(message.json);
  const content = typeof payload.content === "string" ? payload.content : "";
  const origin = typeof payload.origin === "string" ? payload.origin : "";

  // Rows the runtime wrote are notices, not turns: a quiet line keyed by origin.
  if (origin) {
    const notice = payload.kind === "task_result"
      ? { title: labels.originTaskResult, body: "" }
      : runtimeNotice(labels, origin, content);
    const tone = origin === "tool_interrupted" || origin === "completion_blocked" ? "warn" : "info";
    return (
      <div className={`notice-line tone-${tone}`} role="note" aria-label={`${labels.runtimeNotice}: ${notice.title}`}>
        <Icon name={tone === "warn" ? "interrupted" : "history"} size={14} />
        <span className="notice-line-body">
          <strong>{notice.title}</strong>
          {notice.body && <p>{notice.body}</p>}
        </span>
      </div>
    );
  }
  if (message.role === "tool") return <WorkLog items={[answered(undefined, message)]} settled={settled} labels={labels} />;
  if (message.role === "user") return <UserMessage content={content} settled={settled} labels={labels} onRemember={onRemember} />;
  if (message.role === "system") {
    return <div className="msg-system" role="note" aria-label={labels.roleSystem}><Markdown text={content} /></div>;
  }
  const source: AnswerSource = { message };
  return <AssistantMessage source={source} settled={settled} onRemember={onRemember} labels={labels} />;
});

// Do not pass a withheld or missing payload to Markdown, clipboard, notes or a tool group.
function OmittedMessage({ message, labels }: Pick<Props, "message" | "labels">) {
  const title = message.withheld ? labels.messageWithheld : labels.messageOmitted;
  const size = message.contentBytes ? formatByteSize(message.contentBytes) : "";
  return (
    <div className="notice-line tone-info" role="note" aria-label={`${labels.runtimeNotice}: ${title}`}>
      <Icon name="file" size={14} />
      <span className="notice-line-body">
        <strong>{title}</strong>
        {!message.withheld && <p>{labels.messageOmittedBody(size)}</p>}
      </span>
    </div>
  );
}

function UserMessage({ content, settled, labels, onRemember }: { content: string; settled: boolean } & Pick<Props, "labels" | "onRemember">) {
  const remember = useRemember(content, onRemember, labels);
  // ⌘L excerpts sent with the message fold under their header (CP-F02); the text stays exactly as sent.
  const quoted = splitQuotedText(content, QUOTE_HEADERS);
  return (
    <div className={`msg-user${settled ? " is-settled" : ""}`} aria-label={labels.roleUser}>
      <div className="msg-user-bubble">
        {quoted ? quoted.typed : content}
        {quoted && (
          <details className="msg-user-quotes">
            <summary><Icon name="quote" size={12} />{labels.quotes}</summary>
            <p className="msg-user-quotes-header">{quoted.header}</p>
            <Markdown text={quoted.excerpts} />
          </details>
        )}
      </div>
      <div className="msg-actions">
        <CopyAction text={content} labels={labels} />
        {remember.button}
      </div>
      {remember.editor}
    </div>
  );
}

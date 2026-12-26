import { useState } from "react";
import { copyText } from "../../lib/clipboard";
import { runtimeNotice, type RuntimeNoticeCopy } from "../../lib/runtime-notice";
import type { Message } from "../../types";
import { Icon } from "../primitives/Icon";
import { Markdown } from "./Markdown";
import { splitQuotedText } from "../../app/hooks/useEditorSelectionQuotes";
import { copy as appCopy } from "../../lib/i18n/app-copy";
import { messagePayload } from "./thread-entries";
import { formatByteSize } from "../../lib/omp-import";

// A message keeps the header of the language it was sent in, whatever the window shows now.
const QUOTE_HEADERS = Object.values(appCopy).map((locale) => locale.quoteHeader);
import { WorkGroup } from "./WorkGroup";
import { RememberButton, RememberEditor, type RememberLabels, type RememberNote } from "./RememberAction";

type AppCopyKeys = {
  workTitle: string;
  workCalls: string;
  showOutput: string;
  hideOutput: string;
};

type Labels = {
  roleUser: string;
  roleAssistant: string;
  roleTool: string;
  roleSystem: string;
  copy: string;
  copied: string;
  runtimeNotice: string;
  messageThought: string;
  messageWithheld: string;
  originTaskResult: string;
  /** A row larger than the Host's message bound arrives without its content. */
  messageOmitted: string;
  messageOmittedBody: (size: string) => string;
  /** The folded excerpt section of a message sent with ⌘L quotes. */
  quotes: string;
} & RuntimeNoticeCopy &
  AppCopyKeys &
  RememberLabels;

type Props = {
  message: Message;
  labels: Labels;
  // Offered on the user's and the assistant's turns when the thread can take notes.
  onRemember?: RememberNote;
  /** Already there when the thread was drawn: history, so it does not rise in (ThreadWorkspace). */
  settled?: boolean;
};

function CopyAction({ text, labels }: { text: string; labels: Pick<Labels, "copy" | "copied"> }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      className="msg-action"
      aria-label={copied ? labels.copied : labels.copy}
      title={copied ? labels.copied : labels.copy}
      onClick={async () => {
        if (await copyText(text)) {
          setCopied(true);
          window.setTimeout(() => setCopied(false), 1200);
        }
      }}
    >
      <Icon name={copied ? "checkmark" : "copy"} size={12} />
    </button>
  );
}

export function MessageItem(props: Props) {
  if (props.message.withheld || props.message.contentOmitted) return <OmittedMessage message={props.message} labels={props.labels} />;
  return <StoredMessage {...props} />;
}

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

function StoredMessage({ message, labels, onRemember, settled = false }: Props) {
  const arrival = settled ? " is-settled" : "";
  const [noting, setNoting] = useState(false);
  const [saved, setSaved] = useState(false);
  const payload = messagePayload(message.json);
  const content = typeof payload.content === "string" ? payload.content : "";
  const origin = typeof payload.origin === "string" ? payload.origin : "";
  const canRemember = Boolean(onRemember && content.trim());
  const rememberButton = canRemember && <RememberButton saved={saved} labels={labels} onOpen={() => setNoting(true)} />;
  const rememberEditor = canRemember && noting && onRemember && (
    <RememberEditor
      text={content}
      labels={labels}
      onRemember={onRemember}
      onClose={(stored) => {
        setNoting(false);
        if (!stored) return;
        setSaved(true);
        window.setTimeout(() => setSaved(false), 1600);
      }}
    />
  );

  // Rows the runtime wrote are notices, not turns: a quiet line keyed by origin.
  if (origin) {
    const notice = payload.kind === "task_result"
      ? { title: labels.originTaskResult, body: "" }
      : runtimeNotice(labels, origin, content);
    const tone = origin === "tool_interrupted" || origin === "completion_blocked" ? "warn" : "info";
    return (
      <div
        className={`notice-line tone-${tone}`}
        role="note"
        aria-label={`${labels.runtimeNotice}: ${notice.title}`}
      >
        <Icon name={tone === "warn" ? "interrupted" : "history"} size={14} />
        <span className="notice-line-body">
          <strong>{notice.title}</strong>
          {notice.body && <p>{notice.body}</p>}
        </span>
      </div>
    );
  }

  if (message.role === "tool") {
    return <WorkGroup messages={[message]} labels={labels} />;
  }

  const thought = message.role === "assistant" && message.displayThought && (
    <details className="msg-thought">
      <summary>{labels.messageThought}</summary>
      <div>{message.displayThought}</div>
    </details>
  );
  // A tool-only step has no answer to copy or remember. Its calls appear in the following work group.
  if (message.role === "assistant" && !content && Array.isArray(payload.tool_calls)) {
    return thought || null;
  }
  if (thought && !content) return thought;

  if (message.role === "user") {
    // ⌘L excerpts sent with the message fold under their header (CP-F02); the text stays exactly as sent.
    const quoted = splitQuotedText(content, QUOTE_HEADERS);
    return (
      <div className={`msg-user${arrival}`} aria-label={labels.roleUser}>
        <div className="msg-user-bubble">
          {quoted ? quoted.typed : content}
          {quoted && (
            <details className="msg-user-quotes">
              <summary><Icon name="quote" size={12} />{labels.quotes}</summary>
              <p className="msg-user-quotes-header">{quoted.header}</p>
              <Markdown text={quoted.excerpts} />
            </details>
          )}
          <CopyAction text={content} labels={labels} />
        </div>
        {rememberButton && <div className="msg-actions">{rememberButton}</div>}
        {rememberEditor}
      </div>
    );
  }

  if (message.role === "system") {
    return (
      <div className="msg-system" role="note" aria-label={labels.roleSystem}>
        <Markdown text={content || "(empty message)"} />
      </div>
    );
  }

  return (
    <div className={`msg-assistant${arrival}`} aria-label={labels.roleAssistant}>
      {thought}
      <Markdown text={content || "(empty message)"} />
      {content && (
        <div className="msg-actions">
          <CopyAction text={content} labels={labels} />
          {rememberButton}
        </div>
      )}
      {rememberEditor}
    </div>
  );
}

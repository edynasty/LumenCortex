/*
 * The Debug Console (module-4-debug DESIGN §3.12): the IDE bottom panel's second view. It shows the
 * record of the debug session selected in Run and Debug and evaluates in the frame selected in its
 * call stack. Everything it shows and does is the window's (useIdeDebug → useDebugConsole); this view
 * only keeps the draft, which survives hiding the panel and switching workspace.
 */
import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import type { AppCopy } from "../../../lib/i18n/app-copy";
import { fill } from "../../../lib/i18n/fill";
import { Icon } from "../../primitives/Icon";
import { IconButton } from "../../primitives/IconButton";
import { reasonWord, stateWord } from "./debug-copy";
import { isGone } from "./debug-model";
import { useDaemonDebugOutput } from "./useDaemonDebugOutput";
import { EXPRESSION_MAX, type ConsoleLine } from "./useDebugConsole";
import type { IdeDebug } from "./useIdeDebug";
import "./debug.css";

type Props = {
  debug: IdeDebug;
  /** The panel's view tabs, in place of a title. */
  title: ReactNode;
  /** The console is the panel's view in front and the panel is open. */
  visible: boolean;
  /** Bumped when the person asks for the console: the keyboard goes into it. */
  focusRequest: number;
  onClose: () => void;
  labels: AppCopy;
};

const pad = (value: number) => String(value).padStart(2, "0");
function clock(at: string): string {
  const time = new Date(at);
  return Number.isNaN(time.getTime()) ? "" : `${pad(time.getHours())}:${pad(time.getMinutes())}:${pad(time.getSeconds())}`;
}

function lineText(line: ConsoleLine, what: string, labels: AppCopy): string {
  switch (line.kind) {
    case "event":
      switch (line.event) {
        case "started": return fill(labels.dcStarted, { what });
        case "attached": return fill(labels.dcAttached, { what });
        case "stopped": {
          const reason = reasonWord(line.reason ?? "", labels);
          return line.threadId ? fill(labels.dcStopped, { reason, thread: line.threadId }) : fill(labels.dcStoppedReason, { reason });
        }
        case "continued": return labels.dcContinued;
        case "exited": return fill(labels.dcExited, { code: line.exitCode ?? "?" });
        case "terminated": return labels.dcTerminated;
        case "lost": return fill(labels.dcLost, { reason: line.reason || "-" });
        case "closed": return line.cleanupFailed ? labels.dcClosedFailed : labels.dcClosed;
      }
      return "";
    case "value":
      return line.omitted ? `${line.text}\n${labels.dcOutputOmitted}` : line.text;
    case "input":
    case "error":
      return line.text;
    case "refused":
      switch (line.why) {
        case "readOnly": return labels.dcReadOnly;
        case "notFound": return fill(labels.dcNotFound, { name: line.name ?? "" });
        case "notGranted": return labels.dcNotGranted;
        case "startedBefore": return labels.dcStartedBefore;
        case "stale": return labels.dcStale;
      }
  }
}

function lineIcon(line: ConsoleLine) {
  if (line.kind === "error") return <Icon name="failed" size={12} />;
  if (line.kind === "refused") return <Icon name="stale" size={12} />;
  return null;
}

export function DebugConsole({ debug, title, visible, focusRequest, onClose, labels }: Props) {
  const { config, configError, program } = debug;
  const log = debug.console;
  const session = program.selected;
  const { output, retry, clear: clearOutput } = useDaemonDebugOutput(visible, session);
  const [draft, setDraft] = useState("");
  // ↑ / ↓ through the session's earlier expressions; `kept` is the draft from before the first ↑.
  const browsing = useRef<{ index: number; kept: string } | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLOListElement>(null);
  // The record follows its newest line while the person is at its end; scrolled up, it stays put.
  const atEnd = useRef(true);
  const reasonId = useId();
  const grantId = useId();
  const grantAllows = Boolean(program.state?.grant.allowEvaluate);
  const codeGranted = Boolean(session && program.runsCode(session));
  // The grant is the host conversation's: said only once Core's answer for it is in. A session that
  // started before it was given keeps the grant it started with (M4-L12).
  const needsGrant = Boolean(program.state) && !grantAllows;
  const needsRestart = Boolean(session && grantAllows && !codeGranted && !isGone(session));

  useLayoutEffect(() => {
    const element = list.current;
    if (element && atEnd.current) element.scrollTop = element.scrollHeight;
  }, [log.lines, output, visible]);

  useEffect(() => {
    if (focusRequest === 0 || !visible) return;
    const frame = requestAnimationFrame(() => (input.current && !input.current.disabled ? input.current : list.current)?.focus());
    return () => cancelAnimationFrame(frame);
  }, [focusRequest]);

  // Another session has its own history.
  useEffect(() => { browsing.current = null; }, [session?.id]);

  const what = session ? program.programs[session.id] || session.adapterId : "";
  const submit = () => {
    const expression = draft.trim();
    if (!expression || log.blocked || log.evaluating) return;
    browsing.current = null;
    atEnd.current = true;
    setDraft("");
    void log.evaluate(expression);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    // An input method's Enter confirms the candidate; it is not an evaluation.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter") {
      event.preventDefault();
      submit();
      return;
    }
    if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
    const history = log.history;
    if (!history.length) return;
    event.preventDefault();
    const current = browsing.current;
    if (event.key === "ArrowUp") {
      const index = current ? Math.max(0, current.index - 1) : history.length - 1;
      browsing.current = { index, kept: current?.kept ?? draft };
      setDraft(history[index]);
    } else if (current) {
      const index = current.index + 1;
      if (index >= history.length) {
        browsing.current = null;
        setDraft(current.kept);
      } else {
        browsing.current = { ...current, index };
        setDraft(history[index]);
      }
    }
  };

  const head = (
    <header className="terminal-head dc-head">
      {title}
      {program.sessions.length > 1 && session ? (
        <select className="dc-session-select" aria-label={labels.dcSession} value={session.id} onChange={(event) => program.select(event.target.value)}>
          {program.sessions.map((item) => (
            <option key={item.id} value={item.id}>{`${program.programs[item.id] || item.adapterId} · ${stateWord(item.state, labels)}`}</option>
          ))}
        </select>
      ) : session ? (
        <span className="dc-session" title={what}>{`${what} · ${stateWord(session.state, labels)}`}</span>
      ) : null}
      <span className="toolbar-spacer" />
      <IconButton size="sm" label={labels.dcClear} icon={<Icon name="clearLog" size={13} />} disabled={!log.lines.length && !output?.lines.length && !output?.omitted} onClick={() => { log.clear(); clearOutput(); }} />
      <IconButton size="sm" label={`${labels.closePanel} ⌘J`} icon={<Icon name="close" size={14} />} onClick={onClose} />
    </header>
  );

  if (!config) {
    return (
      <div className="dc-pane">
        {head}
        {configError ? <p className="tp-pane-error dc-note">{`${labels.rdReadFailed}: ${configError}`}</p> : <p className="tp-pane-muted dc-note">{labels.rdReading}</p>}
      </div>
    );
  }
  if (!config.source) {
    return (
      <div className="dc-pane">
        {head}
        <p className="tp-pane-muted dc-note">{`${labels.rdNoDebugger}. ${labels.rdNoDebuggerBody}`}</p>
      </div>
    );
  }

  return (
    <div className="dc-pane">
      {head}
      <ol
        ref={list}
        className="dc-log"
        role="log"
        aria-label={labels.dcLog}
        tabIndex={0}
        onScroll={(event) => {
          const element = event.currentTarget;
          atEnd.current = element.scrollHeight - element.scrollTop - element.clientHeight < 4;
        }}
      >
        {config.revision === undefined ? (
          <li className="dc-line is-note">
            <Icon name="about" size={12} />
            <span className="dc-text">{labels.dcOutputNote}</span>
          </li>
        ) : null}
        {output?.omitted ? (
          <li className="dc-line is-note">
            <Icon name="about" size={12} />
            <span className="dc-text">{labels.dcOutputGap}</span>
          </li>
        ) : null}
        {output?.lines.map((line) => (
          <li key={line.offset} className="dc-line"><span className="dc-text">{line.text}</span></li>
        ))}
        {output?.error ? (
          <li className="dc-line is-error">
            <span className="dc-text">{output.error}</span>
            <button type="button" className="rd-inline-link" onClick={retry}>{labels.retry}</button>
          </li>
        ) : null}
        {log.lines.map((line) => (
          <li key={line.id} className={`dc-line is-${line.kind}${line.kind === "input" && line.code ? " is-code" : ""}`}>
            <time className="dc-time" dateTime={line.at}>{clock(line.at)}</time>
            {line.kind === "input" ? <span className="dc-prompt" aria-hidden>›</span> : lineIcon(line)}
            <span className="dc-text">{lineText(line, what, labels)}</span>
            {line.kind === "input" && line.code ? <span className="dc-tag">{labels.dcRunCode}</span> : null}
          </li>
        ))}
      </ol>
      {log.blocked ? <p id={reasonId} className="dc-blocked">{log.blocked}</p> : null}
      <div className="dc-input-row">
        <span className="dc-prompt" aria-hidden>›</span>
        <input
          ref={input}
          className="dc-input"
          aria-label={labels.dcInput}
          aria-describedby={log.blocked ? reasonId : undefined}
          placeholder={log.code ? labels.dcPlaceholderCode : labels.dcPlaceholderName}
          value={draft}
          maxLength={EXPRESSION_MAX}
          disabled={Boolean(log.blocked)}
          spellCheck={false}
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="off"
          onChange={(event) => {
            browsing.current = null;
            setDraft(event.target.value);
          }}
          onKeyDown={onKeyDown}
        />
        <label className={`dc-code${codeGranted ? "" : " is-disabled"}`} title={needsGrant ? labels.dcNotGranted : needsRestart ? labels.dcStartedBefore : labels.dcRunCodeHint}>
          <input
            type="checkbox"
            checked={log.code}
            disabled={!codeGranted}
            aria-describedby={needsGrant || needsRestart ? grantId : undefined}
            onChange={(event) => log.setCode(event.target.checked)}
          />
          <span>{labels.dcRunCode}</span>
          {needsGrant || needsRestart ? <span id={grantId} className="dc-grant-note">{needsGrant ? labels.dcNeedsGrant : labels.dcNeedsRestart}</span> : null}
        </label>
      </div>
    </div>
  );
}

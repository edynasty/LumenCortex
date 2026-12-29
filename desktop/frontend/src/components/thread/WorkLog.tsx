import { useContext, useId, useState, type CSSProperties } from "react";
import { toolKind, toolVerb } from "../../lib/tool-verbs";
import { Fold } from "../primitives/Fold";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { LumenIndicator } from "../primitives/LumenIndicator";
import { PathLabel } from "../primitives/PathLabel";
import { usePresence } from "../primitives/usePresence";
import { ThreadCopyContext, type ThreadCopy } from "./thread-copy";
import { Thought } from "./Thought";
import { summarize, type CallState, type WorkCall, type WorkItem } from "./work-log";
import "./work-log.css";

/** While the run works, the log shows this many of its newest lines. */
const TAIL = 5;

type Labels = { showOutput: string; hideOutput: string; messageThought: string };

type Props = {
  items: readonly WorkItem[];
  /** The turn it belongs to is still at work. */
  live?: boolean;
  /** History: nothing of it moves in. */
  settled?: boolean;
  /** How long a thought took, and its name across the hand-over (Thought). */
  thought?: (seq: number) => { id: string; ms?: number };
  labels: Labels;
};

const MARK: Record<Exclude<CallState, "running">, IconName> = { ok: "checkmark", failed: "close", background: "idle", none: "minus" };

/**
 * The tool calls between two messages, one line each. While the turn is at work its newest lines are on
 * screen; when it is over the log folds to one line that says what was done. A log of one line is that line.
 */
export function WorkLog({ items, live = false, settled = false, thought, labels }: Props) {
  const words = useContext(ThreadCopyContext);
  const [all, setAll] = useState(false);
  // Until it has folded, the log keeps the lines that are folding.
  const whole = usePresence(all, "--dur-base").present;
  const listId = useId();
  if (!items.length) return null;

  const single = items.length === 1;
  const tail = whole ? items.length : Math.min(items.length, TAIL);
  return (
    <div className={`work-log${live && !settled ? " is-live" : ""}`}>
      <Fold open={!single && (!live || items.length > TAIL)}>
        <button type="button" className="log-line log-head" aria-expanded={all} aria-controls={listId} onClick={() => setAll(!all)}>
          <span className="log-mark"><Icon name="expand" size={13} className="log-turn" /></span>
          <Summary items={items} words={words} />
        </button>
      </Fold>
      <Fold open={live || all || single} id={listId}>
        <div
          className={`log-window${whole ? "" : " is-tail"}${tail < items.length ? " has-more" : ""}`}
          style={{ "--shown": tail, "--hidden": items.length - tail } as CSSProperties}
        >
          <ol>
            {items.map((item, index) => {
              const own = item.kind === "thought" ? thought?.(item.seq) : undefined;
              return (
                <li key={item.key} {...(index < items.length - tail ? { inert: "" } : {})}>
                  {item.kind === "thought"
                    ? <Thought text={item.text} id={own?.id ?? item.key} ms={own?.ms} label={labels.messageThought} onOpen={() => setAll(true)} />
                    : <CallLine call={item} labels={labels} onOpen={() => setAll(true)} />}
                </li>
              );
            })}
          </ol>
        </div>
      </Fold>
    </div>
  );
}

function Summary({ items, words }: { items: readonly WorkItem[]; words: ThreadCopy }) {
  const { did, failed, ms } = summarize(items);
  const text = did.map(({ kind, count }) => words.did(kind, count)).join(words.comma);
  return (
    <span className="log-summary">
      {text.charAt(0).toUpperCase() + text.slice(1)}
      {ms !== undefined && ms >= 1000 && ` · ${words.time(ms)}`}
      {failed > 0 && <span className="is-bad"> · {words.failed(failed)}</span>}
    </span>
  );
}

/** Tools whose target is a file or a folder: its name is kept whole and the way to it gives way. */
const PATHS = new Set(["read", "list", "edit", "create", "remove"]);

/** What a call does, in the reader's words, and what it does it to. */
export function CallWords({ call, live = false }: { call: Pick<WorkCall, "tool" | "target" | "moreTargets">; live?: boolean }) {
  const words = useContext(ThreadCopyContext);
  const kind = toolKind(call.tool);
  return (
    <>
      <span className={`log-verb${live ? " is-live-text" : ""}`} title={call.tool}>{toolVerb(call.tool, words.locale)}</span>
      {kind === "call" && <span className="log-tool">{call.tool}</span>}
      {call.target && (
        <span className="log-target" title={call.target}>
          {PATHS.has(kind) && !/\s/.test(call.target) ? <PathLabel path={call.target} /> : call.target}
        </span>
      )}
      {call.moreTargets > 0 && <span className="log-more">{words.more(call.moreTargets)}</span>}
    </>
  );
}

/** How a call stands. A mark that replaces the ring pops in. */
export function LogMark({ state, icon }: { state: CallState; icon?: IconName }) {
  return (
    <span className={`log-mark is-${state}`}>
      {state === "running" ? <LumenIndicator size={13} /> : <Icon name={icon ?? MARK[state]} size={13} />}
    </span>
  );
}

function CallLine({ call, labels, onOpen }: { call: WorkCall; labels: Labels; onOpen: () => void }) {
  const words = useContext(ThreadCopyContext);
  const [open, setOpen] = useState(false);
  const detailId = useId();
  const details = Boolean(call.output.trim() || call.arguments.trim());
  const failed = call.state === "failed";
  const facts = [
    failed && !call.exitCode ? words.callFailed : "",
    call.exitCode ? words.exitCode(call.exitCode) : "",
    call.state === "background" ? words.callBackground : call.state === "none" ? words.callNoResult : "",
    (call.durationMs ?? 0) >= 1000 ? words.time(call.durationMs!) : "",
  ].filter(Boolean).join(" · ");
  const line = (
    <>
      <LogMark key={call.state} state={call.state} />
      <CallWords call={call} live={call.state === "running"} />
      {facts && <span className={`log-facts${failed ? " is-bad" : ""}`}>{facts}</span>}
    </>
  );
  if (!details) return <div className="log-line">{line}</div>;
  return (
    <>
      <button
        type="button"
        className="log-line"
        aria-expanded={open}
        aria-controls={detailId}
        title={open ? labels.hideOutput : labels.showOutput}
        onClick={() => { setOpen(!open); if (!open) onOpen(); }}
      >
        {line}
        <Icon name="expand" size={12} className="log-caret" />
      </button>
      <Fold open={open} id={detailId}>
        <div className="log-details">
          {call.arguments.trim() && <pre aria-label={words.callArguments} tabIndex={0}>{call.arguments}</pre>}
          {call.output.trim() && <pre tabIndex={0}>{call.output}</pre>}
        </div>
      </Fold>
    </>
  );
}

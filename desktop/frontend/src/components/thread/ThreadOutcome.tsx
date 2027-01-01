import { useContext, type ReactNode } from "react";
import { isExternal } from "../../app/hooks/useHarness";
import { isChildSession } from "../../lib/session-ui";
import { fill } from "../../lib/i18n/fill";
import { shortCount, type CheckTally, type RunUsage } from "../../lib/thread-signals";
import type { Message, Session } from "../../types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { CopyAction } from "./CopyAction";
import { Markdown } from "./Markdown";
import { ThreadCopyContext } from "./thread-copy";
import { threadOutcome } from "./thread-outcome";

type Labels = {
  failureTitle: string;
  signalInterrupted: string;
  retry: string;
  /** Honest disclosure that continuing in conversation uses current settings (SR-08). */
  retryCurrentSettingsHint?: string;
  /** Why a child offers no Retry here (HB-D08). */
  childRestartHint: string;
  finalAnswer: string;
  copy: string;
  copied: string;
  outcomeDone: string;
  outcomeChecks: string;
  outcomeCopyFinal: string;
  outcomeOpenChanges: string;
  outcomeOpenInIde: string;
};

type Props = {
  session: Session;
  /** The transcript on screen, to tell whether the final answer is already in it. */
  messages: readonly Message[];
  /** The window shows older history, not the latest run (thread-outcome.ts). */
  historical?: boolean;
  running: boolean;
  busy: boolean;
  settled: boolean;
  /** Core's review hint for an open objective, shown only with the latest completed answer. */
  reviewLabel?: string;
  /** The localized cause, or the status word for a failure without a cause. */
  failureHeadline: string;
  checks?: CheckTally;
  /** What the turn took and changed, each only when it is known. */
  ms?: number;
  usage?: RunUsage;
  files?: number;
  labels: Labels;
  onRetry: () => void;
  onOpenChecks?: () => void;
  /** The thread's Changes view (diff and delivery checklist). */
  onOpenChanges?: () => void;
  /** The IDE on this thread's checkout. */
  onOpenInIde?: () => void;
};

/**
 * How the run ended, where its live line was: the finished turn's quiet footer, or one block for a failure
 * or an interruption with its cause and Retry. The final answer is printed only when it is not a reply
 * already on screen (thread-outcome.ts, CP-F01).
 */
export function ThreadOutcome({ session, messages, historical = false, running, busy, settled, reviewLabel, failureHeadline, checks, ms, usage, files = 0, labels, onRetry, onOpenChecks, onOpenChanges, onOpenInIde }: Props) {
  const words = useContext(ThreadCopyContext);
  if (running) return null;
  if (session.status === "failed" || session.status === "interrupted") {
    const failed = session.status === "failed";
    // A child's run needs its parent's launch authority: Core refuses a plain Retry, so none is offered.
    const child = isChildSession(session);
    const retry = !child && !isExternal(session);
    const hint = child ? labels.childRestartHint : retry ? labels.retryCurrentSettingsHint : undefined;
    return (
      <section className={`block end-block ${failed ? "failure-block" : "interrupted-block"}`} aria-live="polite">
        <Icon name={failed ? "failed" : "interrupted"} size={16} className="block-icon" />
        <div className="end-block-body">
          <h3>{failureHeadline || (failed ? labels.failureTitle : labels.signalInterrupted)}</h3>
          {!failed && failureHeadline && <p>{labels.signalInterrupted}</p>}
          {hint && <p>{hint}</p>}
        </div>
        {retry && (
          <Button variant={failed ? "primary" : "secondary"} icon={<Icon name="retry" size={13} />} disabled={busy} onClick={onRetry}>{labels.retry}</Button>
        )}
      </section>
    );
  }
  const outcome = threadOutcome(session, messages, running, historical);
  if (outcome.kind === "none") return null;

  const facts = [
    ms !== undefined && ms >= 1000 ? words.time(ms) : "",
    usage && usage.tokens > 0 ? words.tokens(shortCount(usage.tokens)) : "",
  ].filter(Boolean);
  const checksText = checks && fill(labels.outcomeChecks, { ...checks });
  const checksTone = checks && (checks.satisfied === checks.required ? "is-ok" : "is-open");
  const actions: ReactNode = (
    <>
      {reviewLabel && <span className="delivery-fact"><Icon name="review" size={12} />{reviewLabel}</span>}
      {facts.map((fact) => <span key={fact} className="delivery-fact">{fact}</span>)}
      {onOpenChanges && (
        <button type="button" className="thread-inline-action" onClick={onOpenChanges}>
          <Icon name="changes" size={12} />{labels.outcomeOpenChanges}{files > 0 && ` · ${words.files(files)}`}
        </button>
      )}
      {checks && (onOpenChecks ? (
        <button type="button" className={`thread-inline-action outcome-checks ${checksTone}`} onClick={onOpenChecks}>
          <Icon name="checkRun" size={12} />{checksText}
        </button>
      ) : <span className={`delivery-fact outcome-checks ${checksTone}`}><Icon name="checkRun" size={12} />{checksText}</span>)}
      {onOpenInIde && (
        <button type="button" className="thread-inline-action" onClick={onOpenInIde}>
          <Icon name="modeIde" size={12} />{labels.outcomeOpenInIde}
        </button>
      )}
    </>
  );
  if (outcome.kind === "tail") {
    return (
      <div className={`delivery-tail${settled ? " is-settled" : ""}`} role="group" aria-label={labels.outcomeDone}>
        <span className="log-mark" title={labels.outcomeDone}><Icon name="done" size={14} /></span>
        {actions}
        <span className="toolbar-spacer" />
        <CopyAction text={outcome.copy} labels={{ copy: labels.outcomeCopyFinal, copied: labels.copied }} />
      </div>
    );
  }
  return (
    <section className={`block result-block${settled ? " is-settled" : ""}`}>
      <header className="block-head">
        <Icon name="done" size={16} className="block-icon" />
        <h3>{labels.finalAnswer}</h3>
        <span className="toolbar-spacer" />
        <CopyAction text={outcome.text} labels={{ copy: labels.outcomeCopyFinal, copied: labels.copied }} />
      </header>
      <div className="block-body"><Markdown text={outcome.text} /></div>
      <footer className="delivery-tail is-inline">{actions}</footer>
    </section>
  );
}

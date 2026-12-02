import { useState } from "react";
import { isChildSession } from "../../lib/session-ui";
import { copyText } from "../../lib/clipboard";
import type { CheckTally } from "../../lib/thread-signals";
import type { Message, Session } from "../../types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { Markdown } from "./Markdown";
import { threadOutcome } from "./thread-outcome";

type Labels = {
  failureTitle: string;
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

function fill(template: string, values: Record<string, number>): string {
  return template.replace(/\{(\w+)\}/g, (match, key: string) => (key in values ? String(values[key]) : match));
}

/**
 * How the run ended, at the foot of the transcript: a failure block with Core's cause and Retry, a
 * Retry action after an interruption, and the final answer (CP-F01, INN-06): a one-line delivery tail
 * when that answer is a reply already on screen, the answer itself only when it is not
 * (thread-outcome.ts). Settled once the Task State resolution is done.
 */
export function ThreadOutcome({ session, messages, historical = false, running, busy, settled, failureHeadline, checks, labels, onRetry, onOpenChecks, onOpenChanges, onOpenInIde }: {
  session: Session;
  /** The transcript on screen, to tell whether the final answer is already in it. */
  messages: readonly Message[];
  /** The window shows older history, not the latest run (thread-outcome.ts). */
  historical?: boolean;
  running: boolean;
  busy: boolean;
  settled: boolean;
  failureHeadline: string;
  checks?: CheckTally;
  labels: Labels;
  onRetry: () => void;
  onOpenChecks?: () => void;
  /** The thread's Changes view (diff and delivery checklist). */
  onOpenChanges?: () => void;
  /** The IDE on this thread's checkout. */
  onOpenInIde?: () => void;
}) {
  const [finalCopied, setFinalCopied] = useState(false);
  const failed = !running && session.status === "failed";
  const interrupted = !running && session.status === "interrupted";
  // A child's run needs its parent's launch authority: Core refuses a plain Retry, so none is offered.
  const child = isChildSession(session);
  const retryAction = (variant: "primary" | "secondary") => child
    ? <p className="thread-outcome-hint">{labels.childRestartHint}</p>
    : (
      <>
        <Button variant={variant} icon={<Icon name="retry" size={13} />} disabled={busy} onClick={onRetry}>
          {labels.retry}
        </Button>
        {labels.retryCurrentSettingsHint && <p className="thread-outcome-hint">{labels.retryCurrentSettingsHint}</p>}
      </>
    );
  const outcome = threadOutcome(session, messages, running, historical);

  const copyFinal = async (text: string) => {
    if (await copyText(text)) {
      setFinalCopied(true);
      window.setTimeout(() => setFinalCopied(false), 1200);
    }
  };
  const copyButton = (text: string, label: string) => (
    <button type="button" className="thread-inline-action" aria-label={finalCopied ? labels.copied : label} onClick={() => void copyFinal(text)}>
      <Icon name={finalCopied ? "checkmark" : "copy"} size={12} />
      {finalCopied ? labels.copied : label}
    </button>
  );
  const checksText = checks && fill(labels.outcomeChecks, { ...checks });
  const checksTone = checks && (checks.satisfied === checks.required ? "is-ok" : "is-open");
  const deliveryActions = (
    <>
      {checks && (onOpenChecks ? (
        <button type="button" className={`thread-inline-action outcome-checks ${checksTone}`} onClick={onOpenChecks}>
          <Icon name="checkRun" size={12} />{checksText}
        </button>
      ) : <span className={`outcome-checks ${checksTone}`}><Icon name="checkRun" size={12} />{checksText}</span>)}
      {onOpenChanges && (
        <button type="button" className="thread-inline-action" onClick={onOpenChanges}>
          <Icon name="changes" size={12} />{labels.outcomeOpenChanges}
        </button>
      )}
      {onOpenInIde && (
        <button type="button" className="thread-inline-action" onClick={onOpenInIde}>
          <Icon name="modeIde" size={12} />{labels.outcomeOpenInIde}
        </button>
      )}
    </>
  );

  return (
    <>
      {failed && (
        <section className="block failure-block" aria-live="polite">
          <header className="block-head">
            <Icon name="failed" size={16} className="block-icon" />
            <span className="block-kicker">{labels.failureTitle}</span>
            <h3>{failureHeadline}</h3>
          </header>
          <footer className="block-actions">{retryAction("primary")}</footer>
        </section>
      )}

      {interrupted && (
        <div className="ledger-action">{retryAction("secondary")}</div>
      )}

      {outcome.kind === "tail" && (
        <div className={`delivery-tail${settled ? " is-settled" : ""}`} role="group" aria-label={labels.outcomeDone}>
          <span className="delivery-tail-state"><Icon name="done" size={14} />{labels.outcomeDone}</span>
          {deliveryActions}
          <span className="toolbar-spacer" />
          {copyButton(outcome.copy, labels.outcomeCopyFinal)}
        </div>
      )}

      {outcome.kind === "block" && (
        <section className={`block result-block${settled ? " is-settled" : ""}`}>
          <header className="block-head">
            <Icon name="done" size={16} className="block-icon" />
            <h3>{labels.finalAnswer}</h3>
            <span className="toolbar-spacer" />
            {copyButton(outcome.text, labels.copy)}
          </header>
          <div className="block-body">
            <Markdown text={outcome.text} />
          </div>
          {(checks || onOpenChanges || onOpenInIde) && <footer className="delivery-tail is-inline">{deliveryActions}</footer>}
        </section>
      )}
    </>
  );
}

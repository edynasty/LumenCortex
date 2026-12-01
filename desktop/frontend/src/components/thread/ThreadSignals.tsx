/*
 * The thread's status signals (COGNITIVE_WORKSPACE_DESIGN.md §4, DT-02a). No bar of their own: an idle
 * or finished thread gets at most two chips at the end of its meta line; a running one names the tool it
 * is in on the progress card it already has; a thread that needs you gets one line with Core's reason and
 * one button that takes you to the action already in the transcript (the approval card, the failure
 * block). Nothing here approves, retries or stops anything itself.
 *
 * The thread view is a size container (thread.css): narrower columns drop the usage chip first, then the
 * checks chip, and never the status word or the button.
 */
import { useCallback, useRef } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { sessionCause } from "../../lib/session-status";
import { sessionPhase } from "../../lib/session-phase";
import { shortCount, type CheckTally, type CurrentTool, type RunUsage } from "../../lib/thread-signals";
import type { Session } from "../../types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";

export type SignalLabels = Pick<
  AppCopy,
  | "signalChecks" | "signalChecksHint" | "signalUsage" | "signalUsageHint" | "signalUsageEstimated"
  | "signalNow" | "signalStep" | "signalGate" | "signalGateAction" | "signalFailedAction"
  | "signalInterrupted" | "signalInterruptedAction" | "signalUnknown" | "signalUnknownHint"
>;

function fill(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (match, key: string) => (key in values ? String(values[key]) : match));
}

/** The chips at the end of the thread's meta line; each only when Core reported it. */
export function SignalChips({ checks, usage, labels, onOpenChecks }: {
  checks?: CheckTally;
  usage?: RunUsage;
  labels: SignalLabels;
  onOpenChecks?: () => void;
}) {
  const checksText = checks && fill(labels.signalChecks, { ...checks });
  const checksHint = checks && fill(labels.signalChecksHint, { ...checks });
  const tone = checks && (checks.satisfied === checks.required ? "is-ok" : "is-open");
  const usageHint = usage && [
    labels.signalUsageHint,
    usage.estimatedTokens > 0 ? fill(labels.signalUsageEstimated, { tokens: shortCount(usage.estimatedTokens) }) : "",
  ].filter(Boolean).join("\n");
  return (
    <>
      {checks && (onOpenChecks ? (
        <button type="button" className={`signal-chip is-checks ${tone}`} title={checksHint} aria-label={checksHint} onClick={onOpenChecks}>
          <Icon name="checkRun" size={12} />{checksText}
        </button>
      ) : (
        <span className={`signal-chip is-checks ${tone}`} title={checksHint}><Icon name="checkRun" size={12} />{checksText}</span>
      ))}
      {usage && (
        <span className="signal-chip is-usage" title={usageHint}>
          {fill(labels.signalUsage, { requests: usage.requests, tokens: shortCount(usage.tokens) })}
          {usage.estimatedTokens > 0 && <span aria-hidden> +≈</span>}
        </span>
      )}
    </>
  );
}

/** The tool the run is in, for the progress card: "Now: edit_file · step 4". */
export function nowText(tool: CurrentTool, labels: SignalLabels): string {
  const now = fill(labels.signalNow, { tool: tool.name });
  return tool.step === undefined ? now : `${now} · ${fill(labels.signalStep, { step: tool.step })}`;
}

/**
 * The ref for the wrapper around the transcript's actions (the approval card, the failure block) and
 * a jump to the first of them. The wrapper has no box (display: contents); the card inside it scrolls.
 */
export function useJumpToAction() {
  const ref = useRef<HTMLDivElement | null>(null);
  const jump = useCallback(() => {
    const target = ref.current?.firstElementChild;
    if (!(target instanceof HTMLElement)) return;
    target.scrollIntoView({ block: "center", behavior: "smooth" });
    target.querySelector<HTMLElement>("button:not([disabled])")?.focus({ preventScroll: true });
  }, []);
  return { ref, jump };
}

/**
 * One line for a thread that needs you, or whose status this build does not know. `onJump` takes the
 * user to the action the transcript already offers: the approval card (only while it is shown, which
 * needs Core's workflow summary) or the failure block and its Retry.
 */
export function ThreadAttention({ session, running, statusLabel, statusDetail, labels, approvalShown, onJump }: {
  session: Session;
  running: boolean;
  statusLabel: string;
  statusDetail: string;
  labels: SignalLabels;
  approvalShown: boolean;
  onJump?: () => void;
}) {
  const phase = sessionPhase(session.status, running);
  if (phase === "unknown") {
    return (
      <p className="thread-attention is-unknown" role="status" title={fill(labels.signalUnknownHint, { status: session.status || "—" })}>
        <Icon name="unknown" size={14} />
        <span>{labels.signalUnknown}</span>
      </p>
    );
  }
  if (phase !== "gate" && phase !== "failed" && phase !== "interrupted") return null;
  const cause = sessionCause(session)?.message?.split("\n")[0] ?? "";
  const headline = phase === "gate" ? labels.signalGate : phase === "interrupted" ? labels.signalInterrupted : statusDetail || statusLabel;
  const action = phase === "gate" ? labels.signalGateAction : phase === "failed" ? labels.signalFailedAction : labels.signalInterruptedAction;
  const text = [headline, cause].filter(Boolean).join(" · ");
  return (
    <div className={`thread-attention is-${phase}`} role="status">
      <Icon name={phase === "gate" ? "gate" : phase === "failed" ? "failed" : "interrupted"} size={14} />
      <span className="thread-attention-text" title={text}>{text}</span>
      {onJump && (phase !== "gate" || approvalShown) && <Button size="sm" variant={phase === "gate" ? "primary" : "secondary"} onClick={onJump}>{action}</Button>}
    </div>
  );
}

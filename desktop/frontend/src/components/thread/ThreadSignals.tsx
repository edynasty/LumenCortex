/*
 * What Core says about a thread that is neither its run nor its answer (COGNITIVE_WORKSPACE_DESIGN.md §4):
 * the context whisper beside its title, and the one line for a status this build cannot act on.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { focusContextNode, useContextGraph, useRefreshContextOnRunEnd } from "../../lib/context-graph-store";
import { contextWhisper, type ContextWhisper } from "../../lib/context-inspector";
import { Icon } from "../primitives/Icon";

export type SignalLabels = Pick<
  AppCopy,
  | "signalGate" | "signalUnknown" | "signalUnknownHint"
  | "ctxExperienceCounterexample" | "ctxStaleEvidence" | "ctxExperienceConditionCheck" | "ctxWhisperHint"
>;

/**
 * The context whisper (CP-F08, INN-01): Core's attention list names an experience counterexample, stale
 * evidence or an experience to check; the chip opens the Inspector's Context page on that item.
 */
export function WhisperChip({ whisper, labels, onOpen }: { whisper: ContextWhisper; labels: SignalLabels; onOpen?: (nodeId: string) => void }) {
  const word = whisper.kind === "counterexample" ? labels.ctxExperienceCounterexample : whisper.kind === "stale" ? labels.ctxStaleEvidence : labels.ctxExperienceConditionCheck;
  const text = whisper.count > 1 ? `${word} · ${whisper.count}` : word;
  const hint = fill(labels.ctxWhisperHint, { count: whisper.total });
  const tone = whisper.kind === "condition" ? "is-quiet" : "is-warn";
  const icon = whisper.kind === "stale" ? "stale" : "context";
  return onOpen ? (
    <button type="button" className={`signal-chip is-context ${tone}`} title={hint} aria-label={`${text}. ${hint}`} onClick={() => onOpen(whisper.nodeId)}>
      <Icon name={icon} size={12} />{text}
    </button>
  ) : (
    <span className={`signal-chip is-context ${tone}`} title={hint}><Icon name={icon} size={12} />{text}</span>
  );
}

/**
 * The thread's context whisper from the Inspector's snapshot: one read per thread, again when a run ends.
 * `openContext` focuses one attention item and opens the Context page; absent without one.
 */
export function useContextWhisper(sessionId: string, running: boolean, onOpenContext?: () => void) {
  const context = useContextGraph(sessionId);
  useRefreshContextOnRunEnd(sessionId, running);
  const openContext = onOpenContext && ((nodeId: string) => { focusContextNode(sessionId, nodeId); onOpenContext(); });
  return { whisper: contextWhisper(context.graph), openContext };
}

/** A status this build does not know is said as such and offers nothing (HB-UNK-01). */
export function UnknownStatus({ status, labels }: { status: string; labels: SignalLabels }) {
  return (
    <p className="notice-line" role="status" title={fill(labels.signalUnknownHint, { status: status || "—" })}>
      <Icon name="unknown" size={14} />
      <span className="notice-line-body">{labels.signalUnknown}</span>
    </p>
  );
}

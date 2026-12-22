import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { ChecksInfo, GitStatus, RuntimeKind, TaskStateInfo, WorktreeConflict, WorktreeConflictReport, WorktreeHandoffPlan, WorktreeInspection } from "../../types";
import { checkState, type CheckStateLabels } from "../inspector/check-state";
import { obligationLabel, type ObligationLabels } from "../inspector/task-obligation";
import { handoffBlockedReason } from "./WorktreeHandoffCard";

/**
 * The delivery checklist (module-2-agents DESIGN §7): each item is a condition and its conclusion says
 * only whether Core's report shows it holds. "na" is said where the condition would hold vacuously (no
 * required check, nothing to apply, never run), so it never reads as work done. Nothing here says
 * "verified": that is VerifyDelivery's verdict, which this checklist does not have.
 */
export type Conclusion = "met" | "unmet" | "na" | "unknown";

/** One Core read: in flight (nothing to say yet), answered, or failed (the item is unknown). */
export type Read<T> = { state: "loading" } | { state: "ok"; value: T } | { state: "error"; error: string };

export type DetailTone = "ok" | "bad" | "warn" | "muted";
/** `title` is the full text where `text` is shortened (a commit's 7-character prefix). */
export type DeliveryDetail = { key: string; tone: DetailTone; text: string; title?: string; mono?: boolean; meta?: string };
export type DeliveryItemId = "committed" | "conflicts" | "handoff" | "checks" | "obligations";
export type DeliveryItem = {
  id: DeliveryItemId;
  label: string;
  /** null until the first read for this session is answered. */
  conclusion: Conclusion | null;
  text: string;
  source: string;
  details: DeliveryDetail[];
};

export type DeliveryLabels = CheckStateLabels &
  ObligationLabels &
  Pick<
    AppCopy,
    | "deliveryLoading"
    | "deliveryReadFailed"
    | "deliveryCommitted"
    | "deliveryCommittedClean"
    | "deliveryUncommitted"
    | "deliveryUncommittedCheckout"
    | "deliveryBorrowed"
    | "deliveryUncertain"
    | "deliveryUnknownReason"
    | "gitStatusIncomplete"
    | "handoffIncomplete"
    | "deliveryWorktreeMissing"
    | "deliveryConflicts"
    | "deliveryNoConflicts"
    | "worktreeConflictsIncomplete"
    | "deliveryConflictFiles"
    | "deliveryHandoff"
    | "deliveryHandoffReady"
    | "deliveryHandoffNothing"
    | "deliveryHandoffBlocked"
    | "deliveryChecks"
    | "deliveryChecksAll"
    | "deliveryChecksSome"
    | "deliveryChecksNone"
    | "deliveryChecksNoneOptional"
    | "deliveryObligations"
    | "deliveryObligationsNone"
    | "deliveryObligationsLeft"
    | "deliveryNotStarted"
    | "deliveryResolvedDone"
    | "deliveryResolvedDropped"
    | "deliveryEvidenceError"
    | "deliverySourceWorktree"
    | "deliverySourceGit"
    | "deliverySourceConflicts"
    | "deliverySourceHandoff"
    | "deliverySourceChecks"
    | "deliverySourceChecksNoGit"
    | "deliverySourceChecksBase"
    | "deliverySourceTask"
    | "handoffSourceDirty"
    | "handoffTargetDirty"
    | "handoffNoCommits"
    | "handoffOverlap"
    | "checksRequired"
    | "checksUntrusted"
    | "taskEvidenceUnavailable"
    | "taskStateUnavailable"
    | "taskStateWithdrawn"
    | "checksOptional"
    | "localRuntime"
  >;

export type DeliverySources = {
  sessionId: string;
  runtimeKind: RuntimeKind;
  /** The session's durable status: a session Core still reports as created has nothing left to do yet. */
  sessionStatus?: string;
  /** Read for a worktree session. */
  worktree: Read<WorktreeInspection>;
  /** Read for a local session: the project checkout. */
  checkout: Read<GitStatus>;
  conflicts: Read<WorktreeConflictReport>;
  /** Read for a worktree session. */
  handoff: Read<WorktreeHandoffPlan>;
  checks: Read<ChecksInfo>;
  task: Read<TaskStateInfo>;
};

type Decision = { conclusion: Conclusion; text: string; details?: DeliveryDetail[]; source?: string };

function item<T>(
  id: DeliveryItemId,
  label: string,
  source: string,
  read: Read<T>,
  labels: DeliveryLabels,
  present: (error: string) => string,
  decide: (value: T) => Decision,
): DeliveryItem {
  if (read.state === "loading") return { id, label, source, conclusion: null, text: labels.deliveryLoading, details: [] };
  if (read.state === "error") return { id, label, source, conclusion: "unknown", text: fill(labels.deliveryReadFailed, { error: present(read.error) }), details: [] };
  const decision = decide(read.value);
  return { id, label, source: decision.source ?? source, conclusion: decision.conclusion, text: decision.text, details: decision.details ?? [] };
}

function committed(sources: DeliverySources, labels: DeliveryLabels, present: (error: string) => string): DeliveryItem {
  if (sources.runtimeKind === "worktree") {
    return item("committed", labels.deliveryCommitted, labels.deliverySourceWorktree, sources.worktree, labels, present, (inspection) => {
      if (inspection.role === "uncertain" || inspection.uncertain || (inspection.incomplete && inspection.role !== "borrower")) {
        return { conclusion: "unknown", text: fill(labels.deliveryUncertain, { reason: inspection.uncertain || labels.deliveryUnknownReason }) };
      }
      // A borrower's worktree belongs to another session, which delivers it. Core answers for a
      // borrower before it stats the path (`worktree_safety.go`), so `exists` is false and there are no
      // files to count: that is "not applicable", never "the directory does not exist".
      if (inspection.role === "borrower") return { conclusion: "na", text: labels.deliveryBorrowed };
      // A worktree that is gone has no files to count: that is not "nothing uncommitted".
      if (!inspection.exists) return { conclusion: "unknown", text: labels.deliveryWorktreeMissing };
      const dirty = inspection.dirtyFiles?.length ?? 0;
      return dirty ? { conclusion: "unmet", text: fill(labels.deliveryUncommitted, { n: dirty }) } : { conclusion: "met", text: labels.deliveryCommittedClean };
    });
  }
  return item("committed", labels.deliveryCommitted, labels.deliverySourceGit, sources.checkout, labels, present, (status) => {
    const dirty = status.files.length;
    if (status.incomplete && dirty === 0) return { conclusion: "unknown", text: labels.gitStatusIncomplete };
    return dirty ? { conclusion: "unmet", text: fill(labels.deliveryUncommittedCheckout, { n: dirty }) } : { conclusion: "met", text: labels.deliveryCommittedClean };
  });
}

/** The conflicts that concern this session: the project checkout's for a local session, its own worktree's otherwise. */
export function relevantConflicts(conflicts: WorktreeConflict[], runtimeKind: RuntimeKind, sessionId: string): WorktreeConflict[] {
  return conflicts.filter((conflict) =>
    conflict.owners.some((owner) => (runtimeKind === "local" ? owner.kind === "local" : owner.sessionId === sessionId)),
  );
}

function conflicts(sources: DeliverySources, labels: DeliveryLabels, present: (error: string) => string): DeliveryItem {
  return item("conflicts", labels.deliveryConflicts, labels.deliverySourceConflicts, sources.conflicts, labels, present, (report) => {
    const mine = relevantConflicts(report.conflicts, sources.runtimeKind, sources.sessionId);
    if (!mine.length) return report.incomplete
      ? { conclusion: "unknown", text: labels.worktreeConflictsIncomplete }
      : { conclusion: "met", text: labels.deliveryNoConflicts };
    const summary = fill(labels.deliveryConflictFiles, { n: mine.length });
    return {
      conclusion: "unmet",
      text: report.incomplete ? `${summary} · ${labels.worktreeConflictsIncomplete}` : summary,
      details: mine.map((conflict) => ({
        key: conflict.path,
        tone: "bad" as const,
        text: conflict.path,
        mono: true,
        meta: conflict.owners
          .filter((owner) => (sources.runtimeKind === "local" ? owner.kind !== "local" : owner.sessionId !== sources.sessionId))
          .map((owner) => (owner.kind === "local" ? labels.localRuntime : owner.branch || owner.path))
          .join(" · "),
      })),
    };
  });
}

function handoff(sources: DeliverySources, labels: DeliveryLabels, present: (error: string) => string): DeliveryItem {
  // A borrowed worktree is delivered by the session that owns it, and Core refuses Apply for a borrower
  // (ErrWorktreeBorrowed) even though its plan has no role check and can report canApply (Core v0.1.4).
  // The inspection decides here; while it is in flight or failed, the plan still speaks for itself.
  const inspection = sources.worktree.state === "ok" ? sources.worktree.value : null;
  if (inspection?.role === "borrower") {
    return { id: "handoff", label: labels.deliveryHandoff, source: labels.deliverySourceWorktree, conclusion: "na", text: labels.deliveryBorrowed, details: [] };
  }
  return item("handoff", labels.deliveryHandoff, labels.deliverySourceHandoff, sources.handoff, labels, present, (plan) => {
    // Core lists the commits as `git cherry` prints them: full hashes.
    const commits: DeliveryDetail[] = plan.commits.map((commit) => ({ key: `c:${commit}`, tone: "muted", text: commit.slice(0, 7), title: commit, mono: true }));
    const target = plan.targetBranch || plan.targetHead?.slice(0, 7) || "HEAD";
    if (plan.canApply) return { conclusion: "met", text: fill(labels.deliveryHandoffReady, { n: plan.commits.length, target }), details: commits };
    if (plan.blockedReason === "incomplete") return { conclusion: "unknown", text: labels.handoffIncomplete, details: commits };
    if (!plan.commits.length && !plan.sourceDirty) return { conclusion: "na", text: labels.deliveryHandoffNothing };
    const reason = handoffBlockedReason(plan, {
      sourceDirty: labels.handoffSourceDirty,
      targetDirty: labels.handoffTargetDirty,
      noCommits: labels.handoffNoCommits,
      overlap: labels.handoffOverlap,
      incomplete: labels.handoffIncomplete,
      precondition: labels.deliveryHandoffBlocked,
    });
    const overlap: DeliveryDetail[] = plan.overlappingFiles.map((path) => ({ key: `o:${path}`, tone: "bad", text: path, mono: true }));
    // Core's own reason may be one of its errors; a refusal without any reason still says it is refused.
    const text = !reason ? labels.deliveryHandoffBlocked : reason === plan.blockedReason ? present(reason) : reason;
    return { conclusion: "unmet", text, details: [...overlap, ...commits] };
  });
}

function checks(sources: DeliverySources, labels: DeliveryLabels, present: (error: string) => string): DeliveryItem {
  return item("checks", labels.deliveryChecks, labels.deliverySourceChecksBase, sources.checks, labels, present, (info) => {
    const all = info.checks ?? [];
    const required = all.filter((check) => check.spec.required);
    const optional = all.length - required.length;
    const source = info.env.head ? fill(labels.deliverySourceChecks, { head: info.env.head.slice(0, 7) }) : labels.deliverySourceChecksNoGit;
    const details: DeliveryDetail[] = [
      ...[...required, ...all.filter((check) => !check.spec.required)].map((check) => {
        const state = checkState(check, labels);
        const tone: DetailTone = state.tone === "passed" ? "ok" : state.tone === "pending" ? "muted" : "bad";
        return { key: `k:${check.spec.id}`, tone, text: check.spec.id, mono: true, meta: `${check.spec.required ? labels.checksRequired : labels.checksOptional} · ${state.detail}` };
      }),
      ...(info.warningCodes?.includes("untrusted_override") ? [{ key: "w:untrusted", tone: "warn" as const, text: labels.checksUntrusted }] : []),
    ];
    if (!required.length) {
      return { conclusion: "na", text: optional ? fill(labels.deliveryChecksNoneOptional, { n: optional }) : labels.deliveryChecksNone, details, source };
    }
    const satisfied = required.filter((check) => check.satisfied).length;
    return satisfied === required.length
      ? { conclusion: "met", text: fill(labels.deliveryChecksAll, { n: required.length }), details, source }
      : { conclusion: "unmet", text: fill(labels.deliveryChecksSome, { n: required.length, m: satisfied }), details, source };
  });
}

function obligations(sources: DeliverySources, labels: DeliveryLabels, present: (error: string) => string): DeliveryItem {
  if (sources.sessionStatus === "created") {
    return { id: "obligations", label: labels.deliveryObligations, source: labels.deliverySourceTask, conclusion: "na", text: labels.deliveryNotStarted, details: [] };
  }
  return item("obligations", labels.deliveryObligations, labels.deliverySourceTask, sources.task, labels, present, (info) => {
    if (info.withdrawn) return { conclusion: "unknown", text: labels.taskStateWithdrawn };
    if (info.stateUnavailable) return { conclusion: "unknown", text: labels.taskStateUnavailable };
    const state = info.state.resolution?.state;
    if (state === "done") return { conclusion: "met", text: labels.deliveryResolvedDone };
    if (state === "dropped") return { conclusion: "na", text: labels.deliveryResolvedDropped };
    if (info.evidenceUnavailable) return { conclusion: "unknown", text: labels.taskEvidenceUnavailable };
    if (info.evidenceError) return { conclusion: "unknown", text: fill(labels.deliveryEvidenceError, { error: present(info.evidenceError) }) };
    const left = info.obligations ?? [];
    if (!left.length) return { conclusion: "met", text: labels.deliveryObligationsNone };
    return {
      conclusion: "unmet",
      text: fill(labels.deliveryObligationsLeft, { n: left.length }),
      details: left.map((obligation) => ({ key: obligation, tone: "bad" as const, text: obligationLabel(labels, obligation) })),
    };
  });
}

/** The checklist in its order; the handoff item exists only for a worktree session. */
export function deliveryItems(sources: DeliverySources, labels: DeliveryLabels, present: (error: string) => string): DeliveryItem[] {
  return [
    committed(sources, labels, present),
    conflicts(sources, labels, present),
    ...(sources.runtimeKind === "worktree" ? [handoff(sources, labels, present)] : []),
    checks(sources, labels, present),
    obligations(sources, labels, present),
  ];
}

/** How many items reached each conclusion; items still loading are not counted. */
export function conclusionCounts(items: DeliveryItem[]): Record<Conclusion, number> {
  const counts: Record<Conclusion, number> = { met: 0, unmet: 0, na: 0, unknown: 0 };
  for (const entry of items) if (entry.conclusion) counts[entry.conclusion] += 1;
  return counts;
}

import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { WorktreeHandoffPlan } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";

type ReasonLabels = Pick<AppCopy, "handoffSourceDirty" | "handoffTargetDirty" | "handoffNoCommits" | "handoffOverlap" | "handoffIncomplete" | "deliveryHandoffBlocked">;

/** Why Core's plan cannot be applied, in the order a person would fix it. */
export function handoffBlockedReason(plan: WorktreeHandoffPlan, labels: ReasonLabels) {
  if (plan.blockedReason === "incomplete") return labels.handoffIncomplete;
  if (plan.sourceDirty) return labels.handoffSourceDirty;
  if (plan.targetDirty) return labels.handoffTargetDirty;
  if (!plan.commits.length) return labels.handoffNoCommits;
  if (plan.overlappingFiles.length) return labels.handoffOverlap;
  if (plan.blockedReason === "worktree_precondition") return labels.deliveryHandoffBlocked;
  return plan.blockedReason || "";
}

/** Apply with its confirmation: the one way a worktree's commits reach the main checkout from the UI. */
export function HandoffApplyButton({ enabled, busy, labels, onApply }: { enabled: boolean; busy: boolean; labels: AppCopy; onApply: () => Promise<void> | void }) {
  const [confirmOpen, setConfirmOpen] = useState(false);
  return (
    <>
      <Button size="sm" variant="primary" disabled={!enabled || busy} onClick={() => setConfirmOpen(true)}>
        {labels.handoffApply}
      </Button>
      <Dialog
        open={confirmOpen}
        title={labels.handoffConfirmTitle}
        description={labels.handoffConfirmBody}
        onOpenChange={setConfirmOpen}
        footer={
          <>
            <Button onClick={() => setConfirmOpen(false)}>{labels.cancel}</Button>
            <Button
              variant="primary"
              disabled={busy}
              onClick={async () => {
                await onApply();
                setConfirmOpen(false);
              }}
            >
              {labels.handoffApply}
            </Button>
          </>
        }
      />
    </>
  );
}

type Props = {
  plan: WorktreeHandoffPlan | null;
  loading: boolean;
  /** An agent works in the worktree: what it will leave there is not known yet. */
  running: boolean;
  busy: boolean;
  notice: string;
  /** A failed read or a failed Apply, as Core reported it. */
  error?: string;
  /** The worktree belongs to another session: Core refuses Apply for it, so no button is offered. */
  borrowed: boolean;
  labels: AppCopy;
  onRefresh: () => void;
  onApply: () => Promise<void> | void;
};

/** The commits that wait to reach the project, whether they can, and the button that brings them there. */
export function WorktreeHandoffCard({ plan, loading, running, busy, notice, error, borrowed, labels, onRefresh, onApply }: Props) {
  const waiting = plan && plan.commits.length > 0 ? plan : null;
  if (!waiting && !notice && !error) return null;
  const blocked = waiting && (running ? labels.scmRunningNote : waiting.canApply ? "" : handoffBlockedReason(waiting, labels));

  return (
    <section className="handoff" aria-label={labels.handoffTitle}>
      <Icon name="apply" size={14} />
      <div className="handoff-text">
        {waiting && (
          <p>
            <span>{labels.handoffCommits} <strong>{waiting.commits.length}</strong> → <code>{waiting.targetBranch || waiting.targetHead?.slice(0, 7) || "HEAD"}</code></span>
            <span className={blocked ? "is-blocked" : "is-ready"}>{blocked || labels.handoffReady}</span>
          </p>
        )}
        {waiting && waiting.overlappingFiles.length > 0 && <p className="handoff-files">{waiting.overlappingFiles.map((path) => <code key={path}>{path}</code>)}</p>}
        {notice && <p className="is-ready" role="status">{labels.handoffApplied}: {notice}</p>}
        {error && <p className="is-failed" role="alert">{error}</p>}
      </div>
      <IconButton size="sm" label={labels.handoffRefresh} icon={<Icon name="refresh" size={13} />} disabled={loading || busy} onClick={onRefresh} />
      {waiting && !borrowed && <HandoffApplyButton enabled={waiting.canApply && !loading && !running} busy={busy} labels={labels} onApply={onApply} />}
    </section>
  );
}

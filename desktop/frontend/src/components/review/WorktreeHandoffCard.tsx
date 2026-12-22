import { useState } from "react";
import type { WorktreeHandoffPlan } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";

export type HandoffReasonLabels = { sourceDirty: string; targetDirty: string; noCommits: string; overlap: string; incomplete: string; precondition: string };
export type HandoffApplyLabels = { apply: string; confirmTitle: string; confirmBody: string; cancel: string };

type Props = {
  plan: WorktreeHandoffPlan | null;
  loading: boolean;
  busy: boolean;
  notice: string;
  /** A failed read or a failed Apply, as Core reported it. */
  error?: string;
  /** The worktree belongs to another session: Core refuses Apply for it, so no button is offered. */
  borrowed?: boolean;
  labels: HandoffReasonLabels & HandoffApplyLabels & {
    title: string;
    target: string;
    commits: string;
    ready: string;
    refresh: string;
    applied: string;
  };
  onRefresh: () => void;
  onApply: () => Promise<void> | void;
};

/** Why Core's plan cannot be applied, in the order a person would fix it. */
export function handoffBlockedReason(plan: WorktreeHandoffPlan, labels: HandoffReasonLabels) {
  if (plan.blockedReason === "incomplete") return labels.incomplete;
  if (plan.sourceDirty) return labels.sourceDirty;
  if (plan.targetDirty) return labels.targetDirty;
  if (!plan.commits.length) return labels.noCommits;
  if (plan.overlappingFiles.length) return labels.overlap;
  if (plan.blockedReason === "worktree_precondition") return labels.precondition;
  return plan.blockedReason || "";
}

/** Apply with its confirmation: the one way a worktree's commits reach the main checkout from the UI. */
export function HandoffApplyButton({ enabled, busy, labels, onApply }: { enabled: boolean; busy: boolean; labels: HandoffApplyLabels; onApply: () => Promise<void> | void }) {
  const [confirmOpen, setConfirmOpen] = useState(false);
  return (
    <>
      <Button size="sm" variant="primary" disabled={!enabled || busy} onClick={() => setConfirmOpen(true)}>
        {labels.apply}
      </Button>
      <Dialog
        open={confirmOpen}
        title={labels.confirmTitle}
        description={labels.confirmBody}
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
              {labels.apply}
            </Button>
          </>
        }
      />
    </>
  );
}

// The Demo's handoff strip: one quiet accent band that says where the commits go and whether
// they can go there; Apply keeps the review's confirm-then-act semantics.
export function WorktreeHandoffCard({ plan, loading, busy, notice, error, borrowed = false, labels, onRefresh, onApply }: Props) {
  if (!plan && !loading && !error) return null;

  return (
    <section className="handoff" aria-label={labels.title}>
      <Icon name="apply" size={15} />
      <div className="handoff-text">
        {plan ? (
          <>
            <span>
              <strong>{labels.title}</strong>
              {" · "}{labels.target} <code>{plan.targetBranch || plan.targetHead?.slice(0, 10) || "HEAD"}</code>
              {" · "}{labels.commits} {plan.commits.length}
            </span>
            {plan.canApply ? (
              <span className="is-ready">
                <Icon name="done" size={12} />{labels.ready}
              </span>
            ) : (
              <span className="is-blocked">
                <Icon name="stale" size={12} />{handoffBlockedReason(plan, labels)}
              </span>
            )}
          </>
        ) : (
          <span>{labels.title}</span>
        )}
        {plan && plan.overlappingFiles.length > 0 && (
          <span className="handoff-files">
            {plan.overlappingFiles.map((path) => <code key={path}>{path}</code>)}
          </span>
        )}
        {notice && <span className="handoff-notice">{labels.applied}: {notice}</span>}
        {error && <span className="handoff-error" role="alert">{error}</span>}
      </div>
      <Button size="sm" variant="ghost" icon={<Icon name="refresh" size={12} />} disabled={loading || busy} onClick={onRefresh}>
        {labels.refresh}
      </Button>
      {plan && !borrowed && <HandoffApplyButton enabled={plan.canApply && !loading} busy={busy} labels={labels} onApply={onApply} />}
    </section>
  );
}

import type { AppCopy } from "../../lib/i18n/app-copy";
import { presentError } from "../../lib/error-presentation";
import { cleanupDependentReason, cleanupRefusalLabel } from "../../lib/worktree-cleanup";
import type { WorktreeInspection, WorktreeRefusal } from "../../types";
import { Icon } from "../primitives/Icon";

const shownItems = 8;

export function WorktreeInspectionSummary({ inspection, labels }: { inspection: WorktreeInspection; labels: AppCopy }) {
  const role = inspection.role || "";
  if (inspection.incomplete && (role === "owner" || !role)) {
    return <p className="worktree-cleanup-note warning" role="status">{labels.worktreeInspectionIncomplete}</p>;
  }
  if (role === "") return <p className="worktree-cleanup-note">{labels.worktreeNone}</p>;

  const dirty = inspection.dirtyFiles ?? [];
  const commits = inspection.unappliedCommits ?? [];
  const ignored = inspection.ignoredFiles ?? [];
  const atRisk = dirty.length + commits.length + ignored.length > 0;
  return (
    <>
      <dl className="worktree-cleanup-identity">
        {inspection.branch && (<><dt>{labels.worktreeRuntime}</dt><dd><code>{inspection.branch}</code></dd></>)}
        {inspection.path && (<><dt /><dd><code title={inspection.path}>{inspection.path}</code></dd></>)}
      </dl>
      {role === "borrower" && <p className="worktree-cleanup-note">{labels.worktreeBorrowed}</p>}
      {role === "uncertain" && (
        <p className="worktree-cleanup-note warning">{labels.worktreeUncertain} {inspection.uncertain}</p>
      )}
      {role === "owner" && !inspection.exists && <p className="worktree-cleanup-note">{labels.worktreeMissing}</p>}
      {role === "owner" && !atRisk && <p className="worktree-cleanup-note safe">{labels.worktreeNothingAtRisk}</p>}
      {role === "owner" && (
        <>
          <RiskList title={labels.worktreeDirtyFiles} items={dirty} />
          <RiskList title={labels.worktreeUnappliedCommits} items={commits.map((commit) => commit.slice(0, 10))} />
          <RiskList
            title={labels.worktreeIgnoredFiles}
            items={ignored}
            note={inspection.ignoredTruncated ? labels.worktreeListTruncated : undefined}
          />
        </>
      )}
    </>
  );
}

export function WorktreeCleanupFeedback({ refusal, error, labels }: { refusal: WorktreeRefusal | null; error: string; labels: AppCopy }) {
  return <>
    {refusal && <div className="worktree-cleanup-refusal" role="alert">
      <Icon name="failed" size={14} />
      <div>
        <p>{labels[cleanupRefusalLabel[refusal.code] ?? "worktreeRefusalChanged"] as string}</p>
        {refusal.dependents && <ul>
          {refusal.dependents.map(({ sessionId, reason }) => (
            <li key={sessionId}><code>{sessionId}</code> {labels[cleanupDependentReason[reason]] as string}</li>
          ))}
        </ul>}
      </div>
    </div>}
    {error && <div className="worktree-cleanup-refusal" role="alert">
      <Icon name="failed" size={14} />
      <p>{presentError(labels, error)}</p>
    </div>}
  </>;
}

function RiskList({ title, items, note }: { title: string; items: string[]; note?: string }) {
  if (!items.length) return null;
  return (
    <section className="worktree-cleanup-risk">
      <h3>{title} <span>{items.length}</span></h3>
      <div className="worktree-cleanup-items">
        {items.slice(0, shownItems).map((item) => <code key={item}>{item}</code>)}
        {items.length > shownItems && <span>+{items.length - shownItems}</span>}
      </div>
      {note && <p className="worktree-cleanup-note">{note}</p>}
    </section>
  );
}

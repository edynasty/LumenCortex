/*
 * Source Control's checkouts: the project's own, then every worktree a thread works in. Each says what is
 * pending there, so the list alone answers what has yet to reach the project.
 */
import type { SessionPhase } from "../../lib/session-phase";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { Session, SessionRuntimeView } from "../../types";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { PhaseMark } from "../sessions/PhaseMark";

export type ScmWorktree = {
  session: Session;
  runtime: SessionRuntimeView;
  title: string;
  phase: SessionPhase;
};

/** What waits in a checkout; absent while it is unknown. */
export type ScmPending = { ahead: number; dirty: number };

type Props = {
  workspace: string;
  checkout: "main" | string;
  worktrees: ScmWorktree[];
  pending: Record<string, ScmPending>;
  /** Changed files of the project's own checkout; null when Core could not read it. */
  changed: number | null | undefined;
  labels: AppCopy;
  onSelect: (checkout: "main" | string) => void;
};

export function worktreeName(runtime: SessionRuntimeView, labels: AppCopy): string {
  return runtime.branch || runtime.path || labels.worktreeRuntime;
}

export function ScmCheckouts({ workspace, checkout, worktrees, pending, changed, labels, onSelect }: Props) {
  return (
    <nav className="page-list" aria-label={labels.sourceControl}>
      <GlideList className="scm-checkouts" row=".scm-row" current=".scm-row.is-current">
        <Row
          id="main"
          icon="local"
          name={folderName(workspace) || labels.scmCheckout}
          title={workspace}
          sub={labels.scmCheckout}
          pending={changed == null ? undefined : { ahead: 0, dirty: changed }}
          current={checkout === "main"}
          labels={labels}
          onSelect={onSelect}
        />
        <h3 className="section-label">{labels.scmWorktrees}{worktrees.length > 0 && <span className="section-count">{worktrees.length}</span>}</h3>
        {worktrees.map(({ session, runtime, title, phase }) => (
          <Row
            key={session.id}
            id={session.id}
            icon="worktree"
            mono
            name={worktreeName(runtime, labels)}
            title={`${worktreeName(runtime, labels)}\n${title}`}
            sub={title}
            phase={phase}
            pending={pending[session.id]}
            current={checkout === session.id}
            labels={labels}
            onSelect={onSelect}
          />
        ))}
        {worktrees.length === 0 && <p className="scm-none">{labels.scmNoWorktrees}</p>}
      </GlideList>
    </nav>
  );
}

export function folderName(path: string): string {
  return path.replace(/\\/g, "/").split("/").filter(Boolean).pop() ?? "";
}

function Row({ id, icon, name, title, sub, mono, phase, pending, current, labels, onSelect }: {
  id: string;
  icon: IconName;
  name: string;
  title: string;
  sub: string;
  mono?: boolean;
  phase?: SessionPhase;
  pending?: ScmPending;
  current: boolean;
  labels: AppCopy;
  onSelect: (checkout: string) => void;
}) {
  return (
    <button
      type="button"
      className={`scm-row${current ? " is-current" : ""}`}
      data-mark-key={id}
      aria-current={current ? "page" : undefined}
      title={title}
      onClick={() => onSelect(id)}
    >
      <Icon name={icon} size={15} />
      <span className="scm-row-text">
        <span className={`scm-row-name${mono ? " mono" : ""}`}>{name}</span>
        <span className="scm-row-sub">
          {/* A thread that has nothing going on says so by saying nothing. */}
          {phase && phase !== "completed" && phase !== "created" && <PhaseMark phase={phase} size={11} />}
          <span>{sub}</span>
        </span>
      </span>
      {pending && <Pending {...pending} labels={labels} />}
    </button>
  );
}

/** Commits that wait to be applied, and files that are not committed yet; nothing where there is neither. */
function Pending({ ahead, dirty, labels }: ScmPending & { labels: AppCopy }) {
  if (ahead === 0 && dirty === 0) return null;
  return (
    <span className="scm-row-counts">
      {ahead > 0 && <Count icon="ahead" count={ahead} label={labels.wtCommits} />}
      {dirty > 0 && <Count icon="dirty" count={dirty} label={labels.wtUncommitted} />}
    </span>
  );
}

function Count({ icon, count, label }: { icon: IconName; count: number; label: string }) {
  return <span title={label} aria-label={`${label}: ${count}`} role="img"><Icon name={icon} size={11} />{count}</span>;
}

/*
 * The project's branch graph: every worktree is a lane that forks off the base and joins it at its HEAD,
 * with a row for each commit that waits to be applied and a dashed circle for files not committed yet. All
 * of it is Core's worktree inspection; a row opens its worktree.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";
import { commitParts } from "./commits";

export type ScmGraphWorktree = {
  sessionId: string;
  branch: string;
  /** Uncommitted files. */
  dirty: number;
  /** Commits still waiting to be applied, "sha message". */
  commits: string[];
};

type Props = {
  baseBranch: string;
  baseHead?: string;
  worktrees: ScmGraphWorktree[];
  labels: AppCopy;
  onSelectCheckout: (sessionId: string) => void;
};

const ROW_H = 34;
const LANE_W = 18;
const LANE_X0 = 14;
const laneColor = (lane: number) => (lane === 0 ? "var(--c1)" : `var(--c${((lane - 1) % 5) + 2})`);

type LaneRow = { lane: number; worktree: ScmGraphWorktree } & (
  | { kind: "commit"; sha: string; message: string }
  | { kind: "dirty" }
  | { kind: "clean" }
);

function laneRows(worktrees: ScmGraphWorktree[]): LaneRow[] {
  return worktrees.flatMap((worktree, index): LaneRow[] => {
    const at = { lane: index + 1, worktree };
    const rows: LaneRow[] = worktree.dirty > 0 ? [{ ...at, kind: "dirty" }] : [];
    for (const commit of worktree.commits) rows.push({ ...at, kind: "commit", ...commitParts(commit) });
    return rows.length > 0 ? rows : [{ ...at, kind: "clean" }];
  });
}

const x = (lane: number) => LANE_X0 + lane * LANE_W;
const y = (row: number) => row * ROW_H + ROW_H / 2;

export function ScmBranchGraph({ baseBranch, baseHead, worktrees, labels, onSelectCheckout }: Props) {
  const rows = laneRows(worktrees);
  // The base is the last row: every lane joins it there.
  const last = rows.length;
  const width = LANE_X0 * 2 + worktrees.length * LANE_W;
  const height = (rows.length + 1) * ROW_H;
  const isFirst = (index: number) => rows[index - 1]?.lane !== rows[index].lane;

  return (
    <GlideList className="scm-graph" row="button" role="list" aria-label={labels.scmGraph}>
      <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} aria-hidden="true">
        {rows.map((row, index) => isFirst(index) && (
          <path
            key={row.worktree.sessionId}
            fill="none"
            stroke={laneColor(row.lane)}
            strokeWidth={2}
            strokeLinecap="round"
            d={`M ${x(row.lane)} ${y(index)} V ${y(last) - ROW_H * 0.6} C ${x(row.lane)} ${y(last) - ROW_H * 0.2}, ${x(0)} ${y(last) - ROW_H * 0.35}, ${x(0)} ${y(last)}`}
          />
        ))}
        {rows.map((row, index) => row.kind === "commit" ? (
          <circle key={index} cx={x(row.lane)} cy={y(index)} r={4.5} fill={laneColor(row.lane)} stroke="var(--surface-content-solid)" strokeWidth={2} />
        ) : (
          <circle key={index} cx={x(row.lane)} cy={y(index)} r={4.5} fill="var(--surface-content-solid)" stroke={laneColor(row.lane)} strokeWidth={1.75} strokeDasharray={row.kind === "dirty" ? "2.2 1.6" : undefined} />
        ))}
        <circle cx={x(0)} cy={y(last)} r={5} fill={laneColor(0)} stroke="var(--surface-content-solid)" strokeWidth={2} />
      </svg>
      {rows.map((row, index) => (
        <div key={`${row.worktree.sessionId}-${index}`} role="listitem">
          <button type="button" className="scm-graph-row" style={{ height: ROW_H, paddingLeft: width }} title={row.worktree.branch} onClick={() => onSelectCheckout(row.worktree.sessionId)}>
            {isFirst(index) && <Ref lane={row.lane} icon="worktree" name={row.worktree.branch} />}
            {row.kind === "commit" && (
              <>
                <span className="scm-graph-text">{row.message || row.sha}</span>
                <code>{row.sha}</code>
              </>
            )}
            {row.kind === "dirty" && <span className="scm-graph-text is-quiet">{labels.wtUncommitted} · {labels.scmFiles(row.worktree.dirty)}</span>}
            {row.kind === "clean" && <span className="scm-graph-text is-quiet">{labels.scmNoCommits}</span>}
          </button>
        </div>
      ))}
      <div role="listitem" className="scm-graph-row" style={{ height: ROW_H, paddingLeft: width }}>
        <Ref lane={0} icon="local" name={baseBranch || labels.scmHead} />
        <span className="scm-graph-text">{baseBranch && labels.scmHead}</span>
        {baseHead && <code>{baseHead.slice(0, 7)}</code>}
      </div>
    </GlideList>
  );
}

function Ref({ lane, icon, name }: { lane: number; icon: "local" | "worktree"; name: string }) {
  return <span className="scm-ref" style={{ ["--lane" as string]: laneColor(lane) }}><Icon name={icon} size={11} /><span>{name}</span></span>;
}

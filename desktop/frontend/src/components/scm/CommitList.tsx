import { useMemo, useRef, type CSSProperties, type KeyboardEvent } from "react";
import type { GitHistory } from "../../types";
import { commitGraph } from "./commit-graph";
import type { ScmCopy } from "./scm-copy";

export type GitCommit = GitHistory["commits"][number];

export function CommitList({ commits, selected, onSelect, filtered, history, t, date }: {
  commits: GitCommit[];
  selected: GitCommit;
  onSelect: (hash: string) => void;
  filtered: boolean;
  history: GitHistory;
  t: ScmCopy;
  date: Intl.DateTimeFormat;
}) {
  const list = useRef<HTMLDivElement>(null);
  // Filtering removes intermediate commits: leave out the graph rather than suggesting new edges.
  const graph = useMemo(() => filtered ? undefined : commitGraph(commits), [commits, filtered]);
  const refs = useMemo(() => {
    const names = new Map<string, string[]>();
    for (const { hash, name } of history.branches) {
      const held = names.get(hash);
      if (held) held.push(name);
      else names.set(hash, [name]);
    }
    return names;
  }, [history]);

  function navigate(event: KeyboardEvent, row: number) {
    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    const last = commits.length - 1;
    const next = event.key === "ArrowDown" ? Math.min(row + 1, last) : event.key === "ArrowUp" ? Math.max(row - 1, 0)
      : event.key === "Home" ? 0 : event.key === "End" ? last : -1;
    if (next < 0) return;
    event.preventDefault();
    onSelect(commits[next].hash);
    list.current?.querySelectorAll<HTMLButtonElement>('[role="option"]')[next].focus();
  }

  const graphWidth = graph ? graph.lanes * 13 + 10 : 0;
  return (
    <div className="git-log-scroll">
      <div ref={list} className="git-log-list" role="listbox" aria-label={t.commits}
        style={{ "--graph-width": `${Math.min(100, graphWidth)}px` } as CSSProperties}>
        {graph && (
          <svg className="git-log-graph" aria-hidden="true" viewBox={`0 0 ${graphWidth} ${commits.length * 32}`} preserveAspectRatio="none">
            {graph.edges.map(({ child, parent, lane, color }, index) => {
              const x = graph.nodes[child].lane * 13 + 11;
              const y = child * 32 + 16;
              const to = lane * 13 + 11;
              const path = parent < 0 ? `M${x} ${y}v14`
                : `M${x} ${y} C${x} ${y + 14} ${to} ${y + 10} ${to} ${y + 24} V${parent * 32 + 16}`;
              return <path key={index} d={path} stroke={`var(--c${color + 1})`} vectorEffect="non-scaling-stroke" strokeDasharray={parent < 0 ? "3 3" : undefined} />;
            })}
          </svg>
        )}
        {commits.map((commit, row) => {
          const { hash, subject, author, timestamp, parents } = commit;
          const active = selected.hash === hash;
          const node = graph?.nodes[row];
          const tips = refs.get(hash);
          const time = date.format(timestamp);
          return (
            <button type="button" key={hash} role="option" aria-selected={active} tabIndex={active ? 0 : -1}
              className="git-log-row" onClick={() => onSelect(hash)} onKeyDown={(event) => navigate(event, row)}
              title={`${subject || t.emptySubject}\n${hash}\n${author} · ${time}`}>
              <span className="git-log-lane" aria-hidden="true">
                {node && <span className={parents.length > 1 ? "is-merge" : ""}
                  style={{ left: `${100 * (node.lane * 13 + 11) / graphWidth}%`, color: `var(--c${node.color + 1})` }} />}
              </span>
              <span className="git-log-subject">
                {tips && <span className="git-log-tip" title={tips.join(", ")}>{tips[0]}{tips.length > 1 && ` +${tips.length - 1}`}</span>}
                <span>{subject || t.emptySubject}</span>
              </span>
              <code>{hash.slice(0, 7)}</code>
              <span className="git-log-author">{author}</span>
              <time dateTime={new Date(timestamp).toISOString()}>{time}</time>
            </button>
          );
        })}
      </div>
    </div>
  );
}

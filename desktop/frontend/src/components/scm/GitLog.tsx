import { useEffect, useMemo, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { GitHistory } from "../../types";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { DesktopSelect, type SelectOption } from "../primitives/Select";
import { CommitDetail } from "./CommitDetail";
import { CommitList } from "./CommitList";
import { gitProblem, GitReadError, type GitProblem } from "./GitReadError";
import { scmCopy, type ScmCopy } from "./scm-copy";
import "./git-log.css";

const LIMIT = 200;
const shortDate = new Intl.DateTimeFormat(undefined, { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const longDate = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "medium" });

type Props = {
  sessionId: string;
  workspace: string;
  labels: AppCopy;
  onOpenFolder?: () => void;
};

type Read = {
  ref: string;
  history?: GitHistory;
  problem?: GitProblem;
  branches?: GitHistory["branches"];
};

function branchOptions(branches: GitHistory["branches"], t: ScmCopy): SelectOption[] {
  const current = branches.find((branch) => branch.current);
  const local: SelectOption[] = [];
  const remote: SelectOption[] = [];
  for (const branch of branches) {
    const group = branch.remote ? t.remote : t.local;
    (branch.remote ? remote : local).push({
      value: `refs/${branch.remote ? "remotes" : "heads"}/${branch.name}`,
      label: branch.name,
      group,
      badge: branch.current ? t.current : undefined,
    });
  }
  return [{ value: "", label: current ? `HEAD · ${current.name}` : "HEAD" }, ...local, ...remote];
}

function Branches({ options, value, onSelect, t }: {
  options: SelectOption[];
  value: string;
  onSelect: (ref: string) => void;
  t: ScmCopy;
}) {
  const [filter, setFilter] = useState("");
  const query = filter.trim().toLowerCase();
  const shown = query ? options.filter(({ label }) => label.toLowerCase().includes(query)) : options;
  return (
    <nav className="git-log-branches" aria-label={t.branches}>
      <label className="search-field page-search">
        <Icon name="search" size={14} />
        <input type="search" placeholder={t.filterBranches} aria-label={t.filterBranches} autoComplete="off" spellCheck={false}
          value={filter} onChange={(event) => setFilter(event.target.value)} />
        {filter && <button type="button" className="page-search-clear" aria-label={t.clearBranches}
          onClick={(event) => {
            event.currentTarget.parentElement?.querySelector("input")?.focus();
            setFilter("");
          }}><Icon name="close" size={14} /></button>}
      </label>
      <div className="git-log-refs">
        {shown.length === 0 && <p className="scm-none" role="status">{t.noBranches}</p>}
        {shown.map(({ label, group, badge, value: ref }, index) => (
          <div key={ref}>
            {group && shown[index - 1]?.group !== group && <h3 className="section-label">{group}</h3>}
            <button type="button" aria-pressed={ref === value} onClick={() => onSelect(ref)} title={label}>
              <Icon name={ref ? "worktree" : "commit"} size={14} />
              <span>{label}</span>
              {badge && <span className="git-log-current" title={badge}><Icon name="checkmark" size={14} /><span className="sr-only">{badge}</span></span>}
            </button>
          </div>
        ))}
      </div>
    </nav>
  );
}

/** The owning page keys this component by workspace and checkout. A branch changes only the
 * history request; the branch chooser stays available while the new answer is in flight. */
export function GitLog({ sessionId, workspace, labels, onOpenFolder }: Props) {
  const t = scmCopy(labels);
  const [ref, setRef] = useState("");
  const [search, setSearch] = useState("");
  const [picked, setPicked] = useState("");
  const [revision, setRevision] = useState(0);
  const [read, setRead] = useState<Read>({ ref: "" });
  const [loading, setLoading] = useState(true);
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    let left = false;
    async function load() {
      setLoading(true);
      try {
        const history = await bridge.gitHistory(sessionId, ref, LIMIT);
        if (!left) setRead({ ref, history, branches: history.branches });
      } catch (error) {
        if (left) return;
        const problem = gitProblem(error);
        setRead((prev) => ({ ref, problem, branches: problem === "error" ? prev.branches : undefined }));
      } finally {
        if (!left) setLoading(false);
      }
    }
    void load();
    const refresh = () => setRevision((n) => n + 1);
    window.addEventListener("focus", refresh);
    return () => { left = true; window.removeEventListener("focus", refresh); };
  }, [sessionId, ref, revision]);

  function choose(next: string) {
    if (next === ref) return;
    setRef(next);
    setPicked("");
    setSearch("");
  }
  const options = useMemo(() => branchOptions(read.branches ?? [], t), [read.branches, t]);
  const history = read.ref === ref ? read.history : undefined;
  const query = search.trim().toLowerCase();
  const commits = useMemo(() => {
    if (!history) return [];
    if (!query) return history.commits;
    return history.commits.filter(({ hash, author, subject }) =>
      hash.includes(query) || author.toLowerCase().includes(query) || subject.toLowerCase().includes(query));
  }, [history, query]);
  const selected = commits.find(({ hash }) => hash === picked) ?? commits[0];
  const error = read.ref === ref && read.problem && !loading && (
    <GitReadError history problem={read.problem} labels={labels} message={t.readLogError}
      workspace={sessionId ? undefined : workspace} onOpenFolder={onOpenFolder} onRetry={() => setRevision((n) => n + 1)} />
  );
  if (error && !read.branches) return error;

  return (
    <section className="git-log" aria-label={t.log} onKeyDown={(event) => {
      if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === "f") {
        event.preventDefault();
        event.stopPropagation();
        field.current?.select();
      }
    }}>
      <Branches options={options} value={ref} onSelect={choose} t={t} />
      <div className="git-log-center" aria-busy={loading}>
        <div className="git-log-tools">
          <DesktopSelect className="git-log-picker" ariaLabel={t.branches} value={ref} options={options} onChange={choose}
            popoverPlacement="bottom" placeholder={t.branches}
            search={{ ariaLabel: t.filterBranches, placeholder: t.filterBranches, emptyLabel: t.noBranches }} />
          <label className="search-field page-search">
            <Icon name="search" size={14} />
            <input type="search" ref={field} placeholder={t.filterCommits} aria-label={t.filterCommits} value={search}
              autoComplete="off" spellCheck={false} onChange={(event) => setSearch(event.target.value)}
              onKeyDown={(event) => {
                if (event.key !== "Escape" || event.nativeEvent.isComposing || !search) return;
                event.preventDefault();
                event.stopPropagation();
                setSearch("");
              }} />
            {search && <button type="button" className="page-search-clear" aria-label={labels.clearFilter}
              onClick={() => { setSearch(""); field.current?.focus(); }}><Icon name="close" size={14} /></button>}
          </label>
          {history && <span className="git-log-count" role="status">{commits.length}{query && ` / ${history.commits.length}`}</span>}
          <IconButton icon={<Icon name="refresh" size={14} />} label={t.refresh} disabled={loading} onClick={() => setRevision((n) => n + 1)} />
        </div>
        {error || (!history ? <div className="scm-blank" role="status">{labels.loading}</div>
          : selected ? <CommitList commits={commits} selected={selected} filtered={Boolean(query)} onSelect={setPicked} history={history} t={t} date={shortDate} />
          : <div className="scm-blank" role="status">
            {query ? t.noResults : t.noCommits}
            {query && <Button size="sm" onClick={() => { setSearch(""); field.current?.focus(); }}>{labels.clearFilter}</Button>}
          </div>)}
        {history?.truncated && <p className="git-log-limited" role="status">{t.partialLog}</p>}
      </div>
      {selected && <CommitDetail key={selected.hash} sessionId={sessionId} commit={selected} labels={labels} date={longDate} onOpenFolder={onOpenFolder} />}
    </section>
  );
}

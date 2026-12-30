import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { GitCommitDetail } from "../../types";
import { Icon } from "../primitives/Icon";
import type { GitCommit } from "./CommitList";
import { gitProblem, GitReadError, type GitProblem } from "./GitReadError";
import { scmCopy } from "./scm-copy";

/** The parent keys this pane by full hash, inside a checkout-keyed log. */
export function CommitDetail({ sessionId, commit, labels, date, onOpenFolder }: {
  sessionId: string;
  commit: GitCommit;
  labels: AppCopy;
  date: Intl.DateTimeFormat;
  onOpenFolder?: () => void;
}) {
  const t = scmCopy(labels);
  const [detail, setDetail] = useState<GitCommitDetail>();
  const [problem, setProblem] = useState<GitProblem>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let left = false;
    async function read() {
      try {
        const result = await bridge.gitCommitDetail(sessionId, commit.hash);
        if (!left) setDetail(result);
      } catch (error) {
        if (!left) setProblem(gitProblem(error));
      }
    }
    void read();
    return () => { left = true; };
  }, [sessionId, commit.hash, attempt]);

  return (
    <section className="git-log-detail" aria-label={t.detail} tabIndex={0}>
      <header>
        <h3>{commit.subject || t.emptySubject}</h3>
        <span>{commit.author} · <time dateTime={new Date(commit.timestamp).toISOString()}>{date.format(commit.timestamp)}</time></span>
        <code>{commit.hash}</code>
        {commit.parents.length > 0 && <span className="git-log-parents">{t.parents}
          {commit.parents.map((hash) => <code key={hash} title={hash}>{hash.slice(0, 7)}</code>)}
        </span>}
        {detail?.body && <p>{detail.body}</p>}
      </header>
      {problem ? (
        <GitReadError history problem={problem} labels={labels} message={t.readDetailError} onOpenFolder={onOpenFolder}
          onRetry={() => { setProblem(undefined); setAttempt(attempt + 1); }} />
      ) : !detail ? <p className="scm-none" role="status">{labels.loading}</p> : (
        <>
          <h4>{t.files} <span className="section-count">{detail.files.length}</span></h4>
          {detail.truncated && <p className="scm-none" role="status">{t.partialFiles}</p>}
          {detail.files.length > 0 ? (
            <ul aria-label={t.files}>
              {detail.files.map(({ path, status }) => {
                const label = t.status[status as keyof typeof t.status] ?? status;
                return (
                  <li key={path}>
                    <code data-status={status} title={label} aria-label={label}>{status}</code>
                    <Icon name="file" size={14} />
                    <span dir="auto">{path}</span>
                  </li>
                );
              })}
            </ul>
          ) : !detail.truncated && <p className="scm-none">{t.noFiles}</p>}
        </>
      )}
    </section>
  );
}

import { useMemo } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { formatByteSize, IMPORT_LIST_LIMIT, importSections, ompSessionTitle, type ImportGroup, type ImportSelection } from "../../lib/omp-import";
import { formatRelative } from "../../lib/relative-time";
import { useNow } from "../../lib/use-now";
import type { ImportSessionSummary } from "../../types";
import { Button } from "../primitives/Button";
import { EmptyState } from "../primitives/EmptyState";
import { Icon } from "../primitives/Icon";
import { LoadingState } from "../primitives/LoadingState";
import { moveRowFocus } from "../sessions/SessionsList";
import { importCopy } from "./import-copy";

type Props = {
  groups: ImportGroup[];
  loading: boolean;
  total: number;
  selected: ImportSelection | null;
  disabled: boolean;
  all: boolean;
  query: string;
  labels: AppCopy;
  locale: Locale;
  onSelect: (selection: ImportSelection) => void;
  onRetry: () => void;
  onShowAll: () => void;
};

function SessionRow({ session, selected, focusable, disabled, now, labels, locale, onSelect }: {
  disabled: boolean;
  focusable: boolean;
  session: ImportSessionSummary;
  selected: boolean;
  now: number;
  labels: AppCopy;
  locale: Locale;
  onSelect: () => void;
}) {
  const imported = session.imported;
  return (
    <button
      type="button"
      className={`omp-row ${selected ? "is-selected" : ""}`}
      aria-pressed={selected}
      title={ompSessionTitle(session)}
      disabled={disabled}
      tabIndex={focusable ? 0 : -1}
      onClick={onSelect}
    >
      <span className="omp-row-main">
        <span className="omp-row-title">
          <strong>{ompSessionTitle(session)}</strong>
          {imported && <span className="omp-badge">{labels.ompImportImported}</span>}
          {imported?.sourceChanged && <span className="omp-badge is-warn">{labels.ompImportSourceChanged}</span>}
        </span>
        {session.cwd && <span className="omp-row-path path" title={session.cwd}>{session.cwd}</span>}
      </span>
      {(!session.redacted || session.children > 0) && (
        <span className="omp-row-meta">
          {!session.redacted && <span>{formatRelative(session.updatedAt, now, locale)}</span>}
          {!session.redacted && session.size > 0 && <span>{formatByteSize(session.size)}</span>}
          {session.children > 0 && <span>{labels.ompImportSubagents(session.children)}</span>}
        </span>
      )}
    </button>
  );
}

export function OmpSessionList({ groups, loading, total, all, query, selected, disabled, labels, locale, onSelect, onRetry, onShowAll }: Props) {
  const now = useNow(30_000);
  const words = importCopy[locale];
  const { here, elsewhere } = useMemo(() => importSections(groups, all), [groups, all]);
  const first = (here[0] ?? elsewhere[0])?.sessions[0];
  const failures = groups.filter((group) => group.error);
  const detected = groups.filter((group) => group.sessions.length);
  const count = detected.reduce((sum, group) => sum + group.sessions.length, 0);
  const limited = detected.some(({ sessions }) => sessions.length >= IMPORT_LIST_LIMIT || sessions.some((s) => s.omitted));
  const status = total > 1 ? words.scan(groups.length, total) : labels.ompImportLoading;
  const section = (title: string, entries: ImportGroup[]) => entries.length > 0 && (
    <section aria-label={title}>
      {all && <h3 className="omp-scope-title">{title}</h3>}
      {entries.map(({ source, sessions }) => (
        <section className="omp-source-group" key={source.id} aria-label={source.name}>
          <h4><span>{source.name}</span><span>{sessions.length}</span></h4>
          {sessions.map((session) => {
            const active = source.id === selected?.source.id && session.path === selected.session.path;
            return (
              <SessionRow
                key={session.path} session={session} selected={active} focusable={selected ? active : first === session}
                now={now} labels={labels} locale={locale} disabled={disabled} onSelect={() => onSelect({ source, session })}
              />
            );
          })}
        </section>
      ))}
    </section>
  );
  return (
    <nav className="omp-list" aria-label={labels.importTitle} onKeyDown={(event) => moveRowFocus(event, ".omp-row:enabled")}>
      {!count && loading ? <LoadingState label={status} compact /> : count > 0 ? (
        <>
          <p className="omp-list-summary" role="status">{loading ? status : words.summary(count, detected.length)}</p>
          {section(labels.ompImportThisWorkspace, here)}
          {section(words.otherProjects, elsewhere)}
          {limited && <p className="omp-list-note">{fill(labels.ompImportLimit, { limit: IMPORT_LIST_LIMIT })}</p>}
        </>
      ) : failures.length === 0 && (
        <EmptyState icon={<Icon name="history" size={18} />} title={query ? words.noMatches : labels.ompImportEmpty} compact
          action={!all && <Button size="sm" variant="secondary" onClick={onShowAll}>{words.searchOther}</Button>} />
      )}
      {failures.length > 0 && (
        <div className="omp-source-error" role="alert">
          <strong>{labels.ompImportListError}</strong>
          {failures.map(({ source, error }) => <p key={source.id}><b>{source.name}</b> · <span>{error}</span></p>)}
          <Button size="sm" variant="secondary" disabled={disabled} onClick={onRetry}>{labels.retry}</Button>
        </div>
      )}
    </nav>
  );
}

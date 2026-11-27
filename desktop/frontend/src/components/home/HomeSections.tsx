/*
 * The home page's two sections under the composer (module-2-agents DESIGN §4): "Needs you" and
 * "Continue". They come from the sessions the app already holds (the live window, the sidebar's source)
 * through the All Sessions rules, so the home page, the sidebar and the "Needs you" folder agree on
 * what needs you. Nothing here asks Core for more.
 */
import { useMemo, type KeyboardEvent, type ReactNode } from "react";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { useNow } from "../../lib/use-now";
import type { Session } from "../../types";
import { Icon } from "../primitives/Icon";
import { SessionBriefRow } from "../sessions/SessionBriefRow";
import { homeSections, sessionEntries, type HomeEntries, type SessionEntry, type SessionsFolder } from "../sessions/sessions-model";
import { sessionRowView } from "../sessions/session-row-view";
import { moveRowFocus } from "../sessions/SessionsList";
import "./home.css";

export type HomeModel = HomeEntries & { titles: ReadonlyMap<string, string> };

/**
 * The sections from the sessions the app holds, or null when there is nothing to show (a new
 * project): the caller then leaves the composer centred, as before (DESIGN §4).
 */
export function useHomeSections(sessions: readonly Session[], activeRunIds: ReadonlySet<string>): HomeModel | null {
  return useMemo(() => {
    const entries = sessionEntries(sessions, activeRunIds);
    const sections = homeSections(entries);
    if (sections.needsYou.length === 0 && sections.resume.length === 0) return null;
    return { ...sections, titles: new Map(entries.map((entry) => [entry.session.id, entry.title])) };
  }, [sessions, activeRunIds]);
}

type Props = {
  model: HomeModel;
  workspace: string;
  labels: AppCopy;
  locale: Locale;
  onOpen: (sessionId: string) => void;
  /** Opens All Sessions on a folder: "All →" of a section. */
  onShowFolder: (folder: SessionsFolder) => void;
};

export function HomeSections({ model: sections, workspace, labels, locale, onOpen, onShowFolder }: Props) {
  const now = useNow(30_000);
  const row = (entry: SessionEntry) =>
    sessionRowView(entry, { workspace, labels, locale, now, titles: sections.titles, agentLabel: () => "" });

  return (
    <div className="home-sections">
      {sections.needsYou.length > 0 && (
        <HomeSection
          id="home-needs-you"
          title={labels.attentionThreads}
          count={sections.needsYouCount}
          labels={labels}
          onShowAll={() => onShowFolder("attention")}
        >
          {sections.needsYou.map((entry) => <SessionBriefRow key={entry.session.id} row={row(entry)} onOpen={onOpen} />)}
        </HomeSection>
      )}
      {sections.resume.length > 0 && (
        <HomeSection id="home-continue" title={labels.homeContinue} labels={labels} onShowAll={() => onShowFolder("all")}>
          {sections.resume.map((entry) => <SessionBriefRow key={entry.session.id} row={row(entry)} onOpen={onOpen} />)}
        </HomeSection>
      )}
    </div>
  );
}

type SectionProps = {
  id: string;
  title: string;
  count?: number;
  labels: AppCopy;
  onShowAll: () => void;
  children: ReactNode;
};

function HomeSection({ id, title, count, labels, onShowAll, children }: SectionProps) {
  return (
    <section className="home-section" aria-labelledby={id}>
      <div className="home-section-head">
        <h3 id={id} className="home-section-title">
          {title}
          {count !== undefined && <span className="home-section-count">{count}</span>}
        </h3>
        <button type="button" className="home-section-all" aria-label={labels.homeSeeAllIn(title)} onClick={onShowAll}>
          {labels.homeSeeAll}
          <Icon name="forward" size={12} />
        </button>
      </div>
      <ul className="home-rows" onKeyDown={(event: KeyboardEvent<HTMLElement>) => moveRowFocus(event, ".brief-row")}>
        {children}
      </ul>
    </section>
  );
}

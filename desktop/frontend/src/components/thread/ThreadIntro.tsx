import { PHASE_HINT, sessionPhase } from "../../lib/session-phase";
import { sessionUI } from "../../lib/session-ui";
import { isExternal } from "../../app/hooks/useHarness";
import type { ReactNode } from "react";
import type { Session, SessionRuntimeView } from "../../types";
import { RuntimeIdentity } from "../runtime/RuntimeIdentity";
import { PhaseMark } from "../sessions/PhaseMark";

// The thread's resolution from Task State (ADR-0006 D2), independent of the run status: a turn that
// ended is not a done objective. Absent until Core's view is read.
export type ThreadResolution = { label: string; tone: "open" | "review" | "done" | "dropped"; title: string };

type Props = {
  session: Session;
  runtime: SessionRuntimeView;
  /** This process runs the session. */
  running: boolean;
  /** The phase's word, computed by the caller from the same status and run (sessionStatusLabel). */
  statusLabel: string;
  statusDetail: string;
  resolution?: ThreadResolution;
  /** Chips at the end of the meta line (ThreadSignals' SignalChips). */
  signals?: ReactNode;
  labels: { localRuntime: string; worktreeRuntime: string; runtimeUnknown: string };
};

/**
 * The thread's title and its one meta line: status, resolution, provider, model and where it runs
 * (module-2-agents DESIGN §6). The status is in the sidebar's words, glyph and tone (DESIGN §2).
 */
export function ThreadIntro({ session, runtime, running, statusLabel, statusDetail, resolution, signals, labels }: Props) {
  const phase = sessionPhase(session.status, running);
  return (
    <section className="task-intro">
      <div className="task-intro-copy">
        {/* The thread's name, as its tab and the sidebar show it: a rename, or a goal carrying quoted
            code (⌘L), keeps the heading short; the goal itself is the first message below. */}
        <h1>{sessionUI(session).title}</h1>
        <div className="task-meta">
          <span className="status-pill">
            <PhaseMark phase={phase} size={12} />
            <span className={PHASE_HINT[phase]}>{statusLabel}</span>
          </span>
          {resolution && (
            <span className={`resolution-pill view-${resolution.tone}`} title={resolution.title}>{resolution.label}</span>
          )}
          {statusDetail && <span>{statusDetail}</span>}
          {!isExternal(session) && session.provider && <span>{session.provider}</span>}
          {!isExternal(session) && session.model && <span>{session.model}</span>}
          <RuntimeIdentity runtime={runtime} localLabel={labels.localRuntime} worktreeLabel={labels.worktreeRuntime} unknownLabel={labels.runtimeUnknown} compact />
          {signals}
        </div>
      </div>
    </section>
  );
}

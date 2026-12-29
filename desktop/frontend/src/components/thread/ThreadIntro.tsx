import type { ReactNode } from "react";
import { sessionUI } from "../../lib/session-ui";
import type { Session } from "../../types";

// The thread's resolution from Task State (ADR-0006 D2), independent of the run status: a turn that
// ended is not a done objective. Absent until Core's view is read.
export type ThreadResolution = { label: string; tone: "open" | "review" | "done" | "dropped"; title: string };

type Props = {
  session: Session;
  resolution?: ThreadResolution;
  /** What else is said about the thread as a whole (its external app, the context whisper). */
  children?: ReactNode;
};

/**
 * The thread's title, and under it only what nothing else on screen says: how its objective stands once
 * that is more than open. The run's state is at the end of the thread, the model and the place it runs in
 * are on the composer.
 */
export function ThreadIntro({ session, resolution, children }: Props) {
  return (
    <header className="task-intro">
      {/* The thread's name, as its tab and the sidebar show it: a rename, or a goal carrying quoted
          code (⌘L), keeps the heading short; the goal itself is the first message below. */}
      <h1>{sessionUI(session).title}</h1>
      <div className="task-meta">
        {resolution && resolution.tone !== "open" && (
          <span className={`resolution-pill view-${resolution.tone}`} title={resolution.title}>{resolution.label}</span>
        )}
        {children}
      </div>
    </header>
  );
}

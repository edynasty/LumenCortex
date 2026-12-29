import type { ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";

/** One line about a checkout that changes what can be done there. */
export function ScmNote({ icon, warn = false, children }: { icon: IconName; warn?: boolean; children: ReactNode }) {
  return (
    <div className={`scm-note${warn ? " is-warn" : ""}`} role="status">
      <Icon name={icon} size={14} />
      <div>{children}</div>
    </div>
  );
}

/** Paths a note writes out; the rest are counted, and in its tooltip. */
const NAMED = 4;

/** Files this checkout and another one both changed; nothing where there are none. */
export function ScmConflicts({ paths, labels }: { paths: readonly string[]; labels: AppCopy }) {
  if (paths.length === 0) return null;
  return (
    <ScmNote icon="stale" warn>
      <p title={labels.worktreeConflictHint}>{labels.worktreeConflictTitle}</p>
      <p className="scm-note-paths" title={paths.join("\n")}>
        {paths.slice(0, NAMED).map((path) => <code key={path}>{path}</code>)}
        {paths.length > NAMED && <span>+{paths.length - NAMED}</span>}
      </p>
    </ScmNote>
  );
}

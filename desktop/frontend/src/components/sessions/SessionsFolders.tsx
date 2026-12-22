/*
 * All Sessions' sidebar (module-2-agents DESIGN §3.1): the folders, each with its count (a zero shows,
 * quieter). The sidebar picks which pile the main area shows; it does not list the sessions again.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { SESSIONS_FOLDERS, type SessionsFolder } from "./sessions-model";

const FOLDER_ICON: Record<SessionsFolder, IconName> = {
  all: "sessions",
  attention: "inbox",
  running: "subagent",
  created: "idle",
  completed: "done",
  unknown: "unknown",
  archived: "archive",
};

export function folderTitle(folder: SessionsFolder, labels: AppCopy): string {
  switch (folder) {
    case "all": return labels.sessionsFolderAll;
    case "attention": return labels.attentionThreads;
    case "running": return labels.runningThreads;
    case "created": return labels.sessionsFolderCreated;
    case "completed": return labels.sessionsFolderCompleted;
    case "unknown": return labels.sessionsFolderUnknown;
    case "archived": return labels.archivedThreads;
  }
}

type Props = {
  folder: SessionsFolder;
  /** Absent until the first read lands; the rows show without numbers meanwhile. */
  counts: Record<SessionsFolder, number> | undefined;
  labels: AppCopy;
  onSelect: (folder: SessionsFolder) => void;
};

export function SessionsFolders({ folder, counts, labels, onSelect }: Props) {
  return (
    <nav className="sidebar-scroll sessions-folders" aria-label={labels.sessionsFolders}>
      <h3 className="section-label">{labels.allSessions}</h3>
      {SESSIONS_FOLDERS.map((item) => {
        const count = counts?.[item];
        const selected = item === folder;
        // Unknown statuses are rare (a newer Core); the row shows only while it holds any, or is open.
        if (item === "unknown" && !selected && !count) return null;
        return (
          <button
            key={item}
            type="button"
            className={`list-row sessions-folder ${item === "archived" ? "is-archive" : ""}`}
            data-folder={item}
            aria-current={selected ? "page" : undefined}
            onClick={() => onSelect(item)}
          >
            <Icon name={FOLDER_ICON[item]} size={15} />
            <span className="list-row-main">{folderTitle(item, labels)}</span>
            {count !== undefined && <span className={`list-row-meta ${count === 0 ? "is-zero" : ""}`}>{count}</span>}
          </button>
        );
      })}
    </nav>
  );
}

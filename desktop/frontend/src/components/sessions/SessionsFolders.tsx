/* All Sessions' folders (module-2-agents DESIGN §3.1): which pile the page shows, each with its count. */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { FilterRow } from "../primitives/FilterRow";
import { SESSIONS_FOLDERS, type SessionsFolder } from "./sessions-model";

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
  /** Absent until the first read lands; the folders show without numbers meanwhile. */
  counts: Record<SessionsFolder, number> | undefined;
  labels: AppCopy;
  onSelect: (folder: SessionsFolder) => void;
};

export function SessionsFolders({ folder, counts, labels, onSelect }: Props) {
  // Unknown statuses are rare (a newer Core); their folder is there only while it holds any, or is open.
  const shown = SESSIONS_FOLDERS.filter((item) => item !== "unknown" || item === folder || counts?.unknown);
  return (
    <FilterRow
      label={labels.sessionsFolders}
      value={folder}
      onChange={onSelect}
      filters={shown.map((item) => ({ value: item, label: folderTitle(item, labels), count: counts?.[item], urgent: item === "attention" }))}
    />
  );
}

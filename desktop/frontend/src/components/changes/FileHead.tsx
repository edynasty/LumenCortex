import { useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { copyText } from "../../lib/clipboard";
import type { DiffScope } from "./git-endpoint";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { PathLabel } from "../primitives/PathLabel";
import type { ChangesCopy } from "./changes-copy";
import type { ChangedFile } from "./changes-loader";
import { DiffCount } from "./DiffCount";
import { firstChangedLine, isDeleted, letterOf } from "./file-view";

export type FileActions = {
  /** The checkout's own actions are absent where it is only read. */
  onStage?: (path: string) => void;
  onUnstage?: (path: string) => void;
  /** Asks first. */
  onRevert?: (path: string) => void;
  onOpenInIde?: (path: string, line?: number) => void;
};

type Props = {
  file: ChangedFile;
  scope: DiffScope;
  open: boolean;
  viewed: boolean;
  fresh: boolean;
  busy: boolean;
  labels: AppCopy;
  copy: ChangesCopy;
  actions: FileActions;
  onToggle: () => void;
  onViewed: (viewed: boolean) => void;
};

/** A file's header: it stays at the top of the view while the file is read. */
export function FileHead({ file, scope, open, viewed, fresh, busy, labels, copy, actions, onToggle, onViewed }: Props) {
  const [menu, setMenu] = useState<{ x: number; y: number; endX: number; endY: number } | null>(null);
  const [copied, setCopied] = useState(false);
  const name = file.path.slice(file.path.lastIndexOf("/") + 1);
  const letter = letterOf(file, scope);

  async function copyPath() {
    if (!(await copyText(file.path))) return;
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1_200);
  }

  const items: ContextMenuItem[] = [
    { id: "copy", label: copy.copyPath, icon: "copy", run: () => void copyPath() },
    ...(actions.onOpenInIde && !isDeleted(file) ? [{ id: "ide", label: labels.reviewOpenInIde, icon: "modeIde" as const, run: () => actions.onOpenInIde?.(file.path, firstChangedLine(file)) }] : []),
    ...(actions.onRevert ? [
      { kind: "separator" as const },
      scope === "worktree"
        ? { id: "stage", label: labels.stage, icon: "plus" as const, disabled: busy, run: () => actions.onStage?.(file.path) }
        : { id: "unstage", label: labels.unstage, icon: "minus" as const, disabled: busy, run: () => actions.onUnstage?.(file.path) },
      { id: "revert", label: labels.revert, icon: "revert" as const, danger: true, disabled: busy, run: () => actions.onRevert?.(file.path) },
    ] : []),
  ];

  return (
    <header className="diff-head" onClick={(event) => { if (!(event.target as Element).closest("button, label")) onToggle(); }}>
      <button type="button" className="diff-head-fold" aria-expanded={open} aria-label={open ? copy.collapse(name) : copy.expand(name)} onClick={onToggle}>
        <Icon name="expand" size={13} />
      </button>
      <span className={`file-status st-${letter}`}>{letter}</span>
      {file.oldPath && <span className="diff-head-old" title={file.oldPath}>{file.oldPath.slice(file.oldPath.lastIndexOf("/") + 1)} →</span>}
      <PathLabel path={file.path} />
      {fresh && <span className="diff-head-fresh" role="img" aria-label={copy.updated} title={copy.updated} />}
      <span className="diff-head-end">
        <span className="diff-head-tools">
          <IconButton size="sm" label={copied ? copy.copied : copy.copyPath} icon={<Icon name={copied ? "checkmark" : "copy"} size={13} />} onClick={() => void copyPath()} />
          {actions.onOpenInIde && !isDeleted(file) && (
            <IconButton size="sm" label={labels.reviewOpenInIde} icon={<Icon name="modeIde" size={13} />} onClick={() => actions.onOpenInIde?.(file.path, firstChangedLine(file))} />
          )}
        </span>
        <DiffCount added={file.added} removed={file.removed} />
        <IconButton
          size="sm"
          label={copy.fileActions(name)}
          icon={<Icon name="more" size={14} />}
          aria-haspopup="menu"
          aria-expanded={menu !== null}
          onClick={(event) => {
            const box = event.currentTarget.getBoundingClientRect();
            setMenu({ x: box.left, y: box.bottom + 4, endX: box.right, endY: box.top - 4 });
          }}
        />
        <label className="diff-viewed" title={copy.markViewed(name)}>
          <input type="checkbox" checked={viewed} onChange={(event) => onViewed(event.target.checked)} />
          <span aria-hidden="true"><Icon name="checkmark" size={11} /></span>
          <span className="diff-viewed-word">{copy.viewed}</span>
        </label>
      </span>
      <ContextMenu open={menu !== null} at={menu ?? { x: 0, y: 0 }} label={copy.fileActions(name)} items={items} onClose={() => setMenu(null)} />
    </header>
  );
}

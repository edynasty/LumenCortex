import { useState } from "react";
import { ChevronsDownUp, ChevronsUpDown, Pilcrow, WrapText } from "lucide-react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { DiffScope } from "../review/useReviewState";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { ICON_STROKE } from "../primitives/icons";
import { IconButton } from "../primitives/IconButton";
import { LumenIndicator } from "../primitives/LumenIndicator";
import { SegmentedControl } from "../primitives/SegmentedControl";
import type { ChangesCopy } from "./changes-copy";
import type { Changes } from "./changes-loader";
import { DiffCount } from "./DiffCount";
import type { ViewPreference } from "./view-preference";

type Props = {
  changes: Changes;
  scope: DiffScope;
  /** The agent's run, said here unless the page around the view says it already. */
  running: boolean;
  viewed: number;
  view: ViewPreference;
  /** Split is offered only where both columns have room to be read. */
  splitFits: boolean;
  /** What of the toolbar has room: the rest moves into its menu. */
  room: "narrow" | "medium" | "wide";
  listOpen: boolean;
  allFolded: boolean;
  labels: AppCopy;
  copy: ChangesCopy;
  onScope: (scope: DiffScope) => void;
  onView: (patch: Partial<ViewPreference>) => void;
  onList: () => void;
  onFoldAll: () => void;
  onRefresh: () => void;
  onStep: (by: 1 | -1) => void;
  onMaximize?: () => void;
  onClose?: () => void;
};

export function ChangesToolbar(props: Props) {
  const { changes, scope, running, viewed, view, splitFits, room, listOpen, allFolded, labels, copy } = props;
  const [menu, setMenu] = useState<{ x: number; y: number; endX: number; endY: number } | null>(null);
  const { files, counts } = changes;
  const added = files.reduce((sum, file) => sum + file.added, 0);
  const removed = files.reduce((sum, file) => sum + file.removed, 0);
  const wide = room === "wide";
  const some = files.length > 0;
  const scoped = counts.staged > 0 || scope === "staged";
  const mode = splitFits ? view.mode : "unified";

  const items: ContextMenuItem[] = [
    ...(room === "narrow" ? [
      { id: "unified", label: labels.unified, checked: mode === "unified", run: () => props.onView({ mode: "unified" }) },
      { id: "split", label: labels.split, detail: splitFits ? undefined : copy.splitNeedsRoom, checked: mode === "split", disabled: !splitFits, run: () => props.onView({ mode: "split" }) },
      { kind: "separator" as const },
    ] : []),
    ...(wide ? [] : [
      { id: "wrap", label: copy.wrap, toggle: true, checked: view.wrap, run: () => props.onView({ wrap: !view.wrap }) },
      { id: "blanks", label: copy.ignoreBlanks, toggle: true, checked: view.ignoreBlanks, run: () => props.onView({ ignoreBlanks: !view.ignoreBlanks }) },
      { kind: "separator" as const },
      { id: "fold", label: allFolded ? copy.expandAll : copy.collapseAll, run: props.onFoldAll },
      { id: "refresh", label: copy.refresh, run: props.onRefresh },
    ]),
    { id: "next", label: copy.nextChange, keys: "]", run: () => props.onStep(1) },
    { id: "previous", label: copy.previousChange, keys: "[", run: () => props.onStep(-1) },
  ];

  return (
    <header className="changes-bar">
      {scoped ? (
        <SegmentedControl<DiffScope>
          size="sm"
          value={scope}
          ariaLabel={labels.reviewDiffScope}
          options={[
            { value: "worktree", label: <>{labels.worktree} <span className="seg-count">{counts.worktree}</span></> },
            { value: "staged", label: <>{labels.staged} <span className="seg-count">{counts.staged}</span></> },
          ]}
          onChange={props.onScope}
        />
      ) : some && <span className="changes-bar-files">{copy.files(files.length)}</span>}
      {some && <DiffCount added={added} removed={removed} />}
      {some && viewed > 0 && room !== "narrow" && <span className="changes-bar-quiet">{copy.viewedCount(viewed, files.length)}</span>}
      {running && (
        <span className="changes-bar-running" role="status" title={copy.working}>
          <LumenIndicator size={12} />
          {/* Beside the scopes a narrow panel has room for the ring alone; its words stay for screen readers. */}
          {scoped && room === "narrow" ? <span className="sr-only">{copy.working}</span> : <span className="is-live-text">{copy.working}</span>}
        </span>
      )}
      <span className="changes-bar-space" />
      {some && room !== "narrow" && (
        <SegmentedControl
          size="sm"
          value={mode}
          ariaLabel={labels.reviewDiffLayout}
          options={[
            { value: "unified", label: labels.unified },
            { value: "split", label: labels.split, title: splitFits ? undefined : `${labels.split} · ${copy.splitNeedsRoom}`, disabled: !splitFits },
          ]}
          onChange={(next) => props.onView({ mode: next })}
        />
      )}
      {some && wide && (
        <span className="changes-bar-group">
          <IconButton label={copy.wrap} active={view.wrap} icon={<WrapText size={14} strokeWidth={ICON_STROKE} />} onClick={() => props.onView({ wrap: !view.wrap })} />
          <IconButton label={copy.ignoreBlanks} active={view.ignoreBlanks} icon={<Pilcrow size={14} strokeWidth={ICON_STROKE} />} onClick={() => props.onView({ ignoreBlanks: !view.ignoreBlanks })} />
          <IconButton
            label={allFolded ? copy.expandAll : copy.collapseAll}
            icon={allFolded ? <ChevronsUpDown size={14} strokeWidth={ICON_STROKE} /> : <ChevronsDownUp size={14} strokeWidth={ICON_STROKE} />}
            onClick={props.onFoldAll}
          />
        </span>
      )}
      <span className="changes-bar-group">
        {some && <IconButton label={copy.fileList} active={listOpen} icon={<Icon name="list" size={14} />} onClick={props.onList} />}
        {(wide || !some) && <IconButton label={copy.refresh} icon={<Icon name="refresh" size={13} />} disabled={changes.refreshing} onClick={props.onRefresh} />}
        {some && (
          <IconButton
            label={copy.options}
            icon={<Icon name="more" size={14} />}
            aria-haspopup="menu"
            aria-expanded={menu !== null}
            onClick={(event) => {
              const box = event.currentTarget.getBoundingClientRect();
              setMenu({ x: box.left, y: box.bottom + 4, endX: box.right, endY: box.top - 4 });
            }}
          />
        )}
        {props.onMaximize && <IconButton label={copy.maximize} icon={<Icon name="ahead" size={14} />} onClick={props.onMaximize} />}
        {props.onClose && <IconButton label={copy.close} icon={<Icon name="close" size={14} />} onClick={props.onClose} />}
      </span>
      <ContextMenu open={menu !== null} at={menu ?? { x: 0, y: 0 }} label={copy.options} items={items} onClose={() => setMenu(null)} />
    </header>
  );
}

/*
 * A row that opens in place: a provider, a server, a skill, an agent. The whole head opens it; its actions
 * lie above that surface and keep their own clicks. The body belongs to the row, so it draws no card.
 */
import { useId, useRef, useState, type ReactNode } from "react";
import { Fold } from "../primitives/Fold";
import { GlideList } from "../primitives/GlideList";
import { Icon } from "../primitives/Icon";

/**
 * Whether the picked row of a list stands folded. Until the user opens or folds one, it does so when there
 * are others to choose from; one that opens with an unsaved edit, or is asked about it, stands open.
 */
export function useFolded({ count, held, asking }: { count: number; held: boolean; asking: boolean }) {
  const [folded, setFolded] = useState<boolean | undefined>(held ? false : undefined);
  return [!asking && (folded ?? count > 1), setFolded] as const;
}

export function ExpandList({ label, children, className = "" }: { label: string; children: ReactNode; className?: string }) {
  return (
    <GlideList row=".expand-head" className={`expand-list ${className}`.trim()}>
      <ul aria-label={label}>{children}</ul>
    </GlideList>
  );
}

export function ExpandRow({ open, onToggle, tile, title, badges, meta, detail, state, actions, dimmed, unsaved, current, onContextMenu, children }: {
  open: boolean;
  onToggle: () => void;
  tile: ReactNode;
  title: ReactNode;
  badges?: ReactNode;
  meta?: ReactNode;
  /** More lines under the meta line: a description, a conflict. */
  detail?: ReactNode;
  /** The row's state at a glance, on the right. */
  state?: ReactNode;
  actions?: ReactNode;
  dimmed?: boolean;
  /** The spoken name of the unsaved mark, while the row holds an unsaved edit and is closed. */
  unsaved?: string;
  current?: boolean;
  onContextMenu?: (event: React.MouseEvent<HTMLElement>) => void;
  children: ReactNode;
}) {
  const id = useId();
  // The rows of a list may share one editor: a row that closes keeps showing its own until it is shut.
  const shown = useRef(children);
  if (open) shown.current = children;
  return (
    <li className={`expand-row${open ? " is-open" : ""}${dimmed ? " is-dimmed" : ""}`}>
      <div className="expand-head" onContextMenu={onContextMenu}>
        <button type="button" className="expand-toggle" aria-expanded={open} aria-controls={open ? id : undefined} aria-current={current ? "true" : undefined} onClick={onToggle}>
          <span className="setting-tile" aria-hidden="true">{tile}</span>
          <span className="expand-text">
            <span className="expand-title"><span className="expand-name">{title}</span>{badges}</span>
            {meta && <span className="expand-meta">{meta}</span>}
            {detail}
          </span>
          {state && <span className="expand-state">{state}</span>}
          {unsaved && !open && <span className="draft-mark" role="img" aria-label={unsaved} title={unsaved} />}
        </button>
        {actions && <span className="expand-actions">{actions}</span>}
        <Icon name="expand" size={14} className="expand-caret" />
      </div>
      <Fold open={open} id={id}><div className="expand-body" {...(open ? {} : { inert: "" })}>{shown.current}</div></Fold>
    </li>
  );
}

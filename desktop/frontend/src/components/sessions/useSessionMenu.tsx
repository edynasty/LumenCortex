/*
 * The session menu (detailed interaction spec §5.6, the items Desktop has today): rename, pin, archive,
 * delete. One menu for the sidebar's thread rows and All Sessions' rows and cards (module-2-agents
 * DESIGN §3.4); "…", a right-click, ⇧F10 and the context-menu key open it. Each surface hosts one.
 */
import { useState, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Dialog } from "../primitives/Dialog";

export type SessionMenuTarget = {
  id: string;
  title: string;
  pinned: boolean;
  archived: boolean;
  /** This process runs it: Core refuses to archive it (ErrArchiveActive) and it cannot be deleted. */
  active: boolean;
};

export type SessionMenuActions = {
  onRename: (sessionId: string, title: string) => void;
  onPin: (sessionId: string, pinned: boolean) => void;
  onArchive: (sessionId: string, archived: boolean) => void;
  /** Starts the delete confirmation (and the worktree cleanup it may offer). */
  onDelete: (sessionId: string) => void;
  /** Stops its run, where the list is the only place to do it. */
  onStop?: (sessionId: string) => void;
};

type At = { x: number; y: number };

export function sessionMenuItems(target: SessionMenuTarget, labels: AppCopy, actions: SessionMenuActions, rename: () => void): ContextMenuItem[] {
  const { onStop } = actions;
  return [
    ...(onStop && target.active ? [{ id: "stop", label: labels.stop, icon: "stop" as const, run: () => onStop(target.id) }, { kind: "separator" as const }] : []),
    { id: "rename", label: labels.renameThread, icon: "edit", run: rename },
    { id: "pin", label: target.pinned ? labels.unpinThread : labels.pinThread, icon: "pin", run: () => actions.onPin(target.id, !target.pinned) },
    {
      id: "archive",
      label: target.archived ? labels.restoreThread : labels.archiveThread,
      icon: "archive",
      disabled: target.active && !target.archived,
      run: () => actions.onArchive(target.id, !target.archived),
    },
    // The destructive item last, apart from the rest (spec §5.6).
    { kind: "separator" },
    { id: "delete", label: labels.deleteThread, icon: "delete", danger: true, disabled: target.active, run: () => actions.onDelete(target.id) },
  ];
}

/** ⇧F10 or the context-menu key: the keyboard's right-click. */
export function isMenuKey(event: KeyboardEvent): boolean {
  return (event.shiftKey && event.key === "F10") || event.key === "ContextMenu";
}

/** Under an element, from its left edge: where a key or a "…" button opens the menu. */
export function menuBelow(element: Element, gap = 0): At {
  const rect = element.getBoundingClientRect();
  return { x: rect.left, y: rect.bottom + gap };
}

/**
 * Handlers that open the menu from a row or a card: a right-click at the pointer, ⇧F10 under it. The
 * element takes the focus first (WebKit does not focus a button it clicks), so the focus comes back to
 * it when the menu or the rename dialog closes.
 */
export function menuTriggers(open: (at: At) => void) {
  return {
    onContextMenu: (event: MouseEvent<HTMLElement>) => {
      event.preventDefault();
      event.currentTarget.focus();
      open({ x: event.clientX, y: event.clientY });
    },
    onKeyDown: (event: KeyboardEvent<HTMLElement>) => {
      if (!isMenuKey(event)) return;
      event.preventDefault();
      event.stopPropagation();
      open(menuBelow(event.currentTarget));
    },
  };
}

export function useSessionMenu(labels: AppCopy, actions: SessionMenuActions): {
  /** The session whose menu is open, for its trigger's aria-expanded. */
  openId: string;
  open: (target: SessionMenuTarget, at: At) => void;
  node: ReactNode;
} {
  const [menu, setMenu] = useState<{ target: SessionMenuTarget; at: At } | null>(null);
  const [renaming, setRenaming] = useState<{ id: string; value: string } | null>(null);
  // The dialog keeps its last open value while it plays its exit (Dialog), so the text is not cleared on close.
  const [renameOpen, setRenameOpen] = useState(false);

  const rename = () => {
    const value = renaming?.value.trim();
    if (!renaming || !value) return;
    actions.onRename(renaming.id, value);
    setRenameOpen(false);
  };

  const node = (
    <>
      <ContextMenu
        open={menu !== null}
        at={menu?.at ?? { x: 0, y: 0 }}
        label={labels.threadMenu}
        items={menu ? sessionMenuItems(menu.target, labels, actions, () => {
          setRenaming({ id: menu.target.id, value: menu.target.title });
          setRenameOpen(true);
        }) : []}
        onClose={() => setMenu(null)}
      />
      <Dialog
        open={renameOpen}
        title={labels.renameThread}
        closeLabel={labels.cancel}
        onOpenChange={setRenameOpen}
        footer={
          <>
            <Button onClick={() => setRenameOpen(false)}>{labels.cancel}</Button>
            <Button variant="primary" disabled={!renaming?.value.trim()} onClick={rename}>{labels.save}</Button>
          </>
        }
      >
        {/* data-autofocus, not autoFocus: the menu hands the focus back to its opener first, and the
            dialog remembers that opener as the place to return to. */}
        <input
          className="input"
          value={renaming?.value ?? ""}
          aria-label={labels.renameThread}
          data-autofocus
          onChange={(event) => setRenaming((current) => current && { ...current, value: event.target.value })}
          onKeyDown={(event) => {
            if (event.key !== "Enter" || event.nativeEvent.isComposing) return;
            event.preventDefault();
            rename();
          }}
        />
      </Dialog>
    </>
  );

  return {
    openId: menu?.target.id ?? "",
    open: (target, at) => setMenu({ target, at }),
    node,
  };
}

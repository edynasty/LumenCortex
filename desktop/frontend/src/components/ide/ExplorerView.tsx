/*
 * The IDE's Explorer: the checkout the IDE works on (module-3-ide/DESIGN.md §4) as a lazily read tree
 * over Core's bounded listings (useDirTree), decorated with that checkout's Git status. The header
 * names the checkout, as the command center does. VS Code's gestures: a click previews a file, a
 * double-click or Enter keeps it open, the active editor's file is revealed and marked. One tab stop;
 * ↑/↓ move, → opens a folder or steps in, ← closes it or steps out.
 */
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from "react";
import { fileGlyph } from "../inspector/FilesPanel";
import { Button } from "../primitives/Button";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { copyText } from "../../lib/clipboard";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { useDirTree, type DirTree } from "../../lib/useDirTree";
import type { DirEntry } from "../../types";
import type { Change } from "../../workbench/ide/git-status";
import { ancestors } from "../../workbench/ide/resources";
import type { CheckoutEndpoint } from "./checkout-endpoint";

type Props = {
  workspace: string;
  /** The checkout the tree lists; another one starts from a folded, unread tree. */
  endpoint: CheckoutEndpoint;
  /** The checkout's name: the project's for the project checkout, else the worktree's branch. */
  name: string;
  /** The view is on screen; the tree is read the first time it is. */
  visible: boolean;
  /** The active editor's path: revealed and marked. */
  activePath: string | null;
  decorations: { files: Map<string, Change>; dirs: Set<string> };
  labels: AppCopy;
  /** Bumped to move keyboard focus into the tree (⇧⌘E). */
  focusRequest: number;
  onOpen: (path: string, preview: boolean) => void;
  onOpenChanges: (change: Change) => void;
  /** The root could not be read: read the checkout again. */
  onRetry: () => void;
  /** The root of a worktree could not be read: pin the IDE to the project checkout. */
  onUseProjectCheckout: () => void;
};

export type TreeRow =
  | { kind: "entry"; entry: DirEntry; depth: number; open: boolean }
  | { kind: "note"; key: string; depth: number; text: string; error: boolean };

/** The rows on screen, in order: every entry of every open directory, plus a note per unreadable or cut listing. */
export function treeRows(tree: Pick<DirTree, "listings" | "errors" | "expanded">, labels: Pick<AppCopy, "filesError" | "filesTruncated">): TreeRow[] {
  const rows: TreeRow[] = [];
  const walk = (path: string, depth: number) => {
    const listing = tree.listings[path];
    if (!listing) {
      const error = tree.errors[path];
      if (error && depth > 0) rows.push({ kind: "note", key: `error:${path}`, depth, text: `${labels.filesError}: ${error}`, error: true });
      return;
    }
    for (const entry of listing.entries) {
      const open = entry.kind === "dir" && Boolean(tree.expanded[entry.path]);
      rows.push({ kind: "entry", entry, depth, open });
      if (open) walk(entry.path, depth + 1);
    }
    if (listing.truncated) rows.push({ kind: "note", key: `cut:${path}`, depth, text: labels.filesTruncated, error: false });
  };
  walk("", 0);
  return rows;
}

function parentPath(path: string): string {
  const at = path.lastIndexOf("/");
  return at === -1 ? "" : path.slice(0, at);
}

export function ExplorerView({ workspace, endpoint, name, visible, activePath, decorations, labels, focusRequest, onOpen, onOpenChanges, onRetry, onUseProjectCheckout }: Props) {
  const tree = useDirTree(`${workspace}\n${endpoint.key}`, visible, endpoint.listDir);
  const { setExpanded, toggle } = tree;
  const rows = useMemo(() => treeRows(tree, labels), [tree.listings, tree.errors, tree.expanded, labels]);
  const entries = useMemo(() => rows.flatMap((row) => (row.kind === "entry" ? [row] : [])), [rows]);
  const [focused, setFocused] = useState("");
  const [menu, setMenu] = useState<{ x: number; y: number; entry: DirEntry } | null>(null);
  const treeRef = useRef<HTMLDivElement>(null);

  // Auto reveal: opening an editor opens the folders above its file, once per editor that becomes
  // active (deferred while the view is hidden). Showing the view again leaves folded folders folded.
  const revealed = useRef<string | null>(null);
  // Another checkout's tree is read from scratch, and its active file revealed there.
  useEffect(() => {
    revealed.current = null;
  }, [endpoint]);
  useEffect(() => {
    if (!visible || !activePath || revealed.current === activePath) return;
    revealed.current = activePath;
    for (const dir of ancestors(activePath)) setExpanded(dir, true);
  }, [visible, activePath, setExpanded, endpoint]);

  useEffect(() => {
    if (focusRequest === 0) return;
    const row = treeRef.current?.querySelector<HTMLElement>('[role="treeitem"][tabindex="0"]');
    (row ?? treeRef.current)?.focus();
  }, [focusRequest]);
  // The tree held the keyboard while it had no rows (a focus request before the listing came): hand
  // it to the tab-stop row once there is one.
  useEffect(() => {
    const list = treeRef.current;
    if (!list || document.activeElement !== list) return;
    list.querySelector<HTMLElement>('[role="treeitem"][tabindex="0"]')?.focus();
  }, [entries]);

  const tabStop = entries.some((row) => row.entry.path === focused)
    ? focused
    : activePath && entries.some((row) => row.entry.path === activePath) ? activePath : entries[0]?.entry.path ?? "";

  const focusRow = (path: string) => {
    setFocused(path);
    requestAnimationFrame(() => {
      const rows = treeRef.current?.querySelectorAll<HTMLElement>('[role="treeitem"]') ?? [];
      Array.from(rows).find((row) => row.dataset.path === path)?.focus();
    });
  };

  const activate = (entry: DirEntry, preview: boolean) => {
    if (entry.kind === "dir") toggle(entry.path);
    else onOpen(entry.path, preview);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const index = entries.findIndex((row) => row.entry.path === tabStop);
    const row = entries[index];
    if (!row) return;
    const { entry } = row;
    let handled = true;
    if (event.key === "ArrowDown") {
      if (entries[index + 1]) focusRow(entries[index + 1].entry.path);
    } else if (event.key === "ArrowUp") {
      if (entries[index - 1]) focusRow(entries[index - 1].entry.path);
    } else if (event.key === "Home") {
      focusRow(entries[0].entry.path);
    } else if (event.key === "End") {
      focusRow(entries[entries.length - 1].entry.path);
    } else if (event.key === "ArrowRight") {
      if (entry.kind === "dir" && !row.open) setExpanded(entry.path, true);
      else if (entry.kind === "dir" && entries[index + 1]?.depth === row.depth + 1) focusRow(entries[index + 1].entry.path);
    } else if (event.key === "ArrowLeft") {
      if (entry.kind === "dir" && row.open) setExpanded(entry.path, false);
      else if (row.depth > 0) focusRow(parentPath(entry.path));
    } else if (event.key === "Enter") {
      if (event.nativeEvent.isComposing || event.keyCode === 229) return;
      activate(entry, false);
    } else if (event.key === " ") {
      activate(entry, true);
    } else {
      handled = false;
    }
    if (handled) event.preventDefault();
  };

  const openMenu = (event: MouseEvent, entry: DirEntry) => {
    event.preventDefault();
    setFocused(entry.path);
    setMenu({ x: event.clientX, y: event.clientY, entry });
  };

  const menuItems = (entry: DirEntry): ContextMenuItem[] => {
    const change = decorations.files.get(entry.path);
    return [
      ...(entry.kind !== "dir" ? [{ id: "open", label: labels.ideOpenFile, icon: "file" as const, run: () => onOpen(entry.path, false) }] : []),
      ...(change ? [{ id: "changes", label: labels.ideOpenChanges, icon: "diff" as const, run: () => onOpenChanges(change) }] : []),
      ...(entry.kind !== "dir" || change ? [{ kind: "separator" as const }] : []),
      { id: "copy", label: labels.filesCopyPath, icon: "copy", run: () => void copyText(entry.path) },
      { id: "reveal", label: labels.filesReveal, icon: "reveal", run: () => void endpoint.reveal(entry.path).catch(() => undefined) },
    ];
  };

  const root = tree.listings[""];
  const rootError = tree.errors[""];
  return (
    <section className="ide-view" aria-label={labels.ideExplorer}>
      <header className="ide-view-head">
        <h2>{labels.ideExplorer}</h2>
        <span className="ide-view-sub" title={endpoint.key ? undefined : workspace}>{name}</span>
        <span className="ide-view-actions">
          <IconButton size="sm" label={labels.filesRefresh} icon={<Icon name="refresh" size={14} />} onClick={tree.refresh} />
          <IconButton size="sm" label={labels.ideCollapseFolders} icon={<Icon name="collapse" size={14} />} onClick={tree.collapseAll} />
        </span>
      </header>
      {rootError ? (
        <div className="ide-view-note is-error" role="alert">
          <p>{`${labels.filesError}: ${rootError}`}</p>
          <span className="ide-view-note-actions">
            <Button
              size="sm"
              onClick={() => {
                onRetry();
                tree.refresh();
              }}
            >
              {labels.retry}
            </Button>
            {endpoint.key !== "" ? <Button size="sm" variant="ghost" onClick={onUseProjectCheckout}>{labels.ideTetherUseProject}</Button> : null}
          </span>
        </div>
      ) : null}
      {tree.loading[""] && !root ? <p className="ide-view-note">{labels.filesLoading}</p> : null}
      {root && !root.truncated && root.entries.length === 0 ? <p className="ide-view-note">{labels.filesEmpty}</p> : null}
      <div ref={treeRef} className="ide-tree" role="tree" aria-label={labels.ideExplorer} tabIndex={-1} onKeyDown={onKeyDown}>
        {rows.map((row) => {
          const indent = { paddingLeft: 6 + row.depth * 12 };
          if (row.kind === "note") {
            return <p key={row.key} className={`ide-tree-note${row.error ? " is-error" : ""}`} style={indent}>{row.text}</p>;
          }
          const { entry, open } = row;
          const change = decorations.files.get(entry.path);
          const dirty = entry.kind === "dir" && decorations.dirs.has(entry.path);
          const active = entry.path === activePath;
          return (
            <div
              key={entry.path}
              data-path={entry.path}
              role="treeitem"
              aria-level={row.depth + 1}
              aria-expanded={entry.kind === "dir" ? open : undefined}
              aria-selected={active}
              tabIndex={entry.path === tabStop ? 0 : -1}
              className={`ide-tree-row${active ? " is-active" : ""}${change ? ` is-${change.tone}` : ""}`}
              style={indent}
              title={entry.path}
              onFocus={() => setFocused(entry.path)}
              onClick={(event) => {
                // The second click of a double-click would fold the folder the first one opened.
                if (entry.kind === "dir" && event.detail > 1) return;
                activate(entry, true);
              }}
              onDoubleClick={() => entry.kind !== "dir" && onOpen(entry.path, false)}
              onContextMenu={(event) => openMenu(event, entry)}
            >
              {entry.kind === "dir"
                ? <Icon name={open ? "collapse" : "expand"} size={12} className="ide-tree-chevron" />
                : <span className="ide-tree-chevron" aria-hidden />}
              <Icon name={entry.kind === "dir" ? (open ? "folderOpen" : "folder") : fileGlyph(entry)} size={14} className="ide-tree-glyph" />
              <span className="ide-tree-name">{entry.name}</span>
              {change ? <span className="ide-change-letter">{change.letter}</span> : null}
              {dirty ? <span className="ide-tree-dot" aria-hidden /> : null}
            </div>
          );
        })}
      </div>
      <ContextMenu
        open={menu !== null}
        at={menu ?? { x: 0, y: 0 }}
        label={menu?.entry.name ?? ""}
        items={menu ? menuItems(menu.entry) : []}
        onClose={() => setMenu(null)}
      />
    </section>
  );
}

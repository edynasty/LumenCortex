/*
 * The Agents workspace's part of the title row, everything right of the lead: Back and Forward (the
 * active tab's history), the tabs, the drag spacer, and the palette, terminal, changes and activity-panel
 * buttons. The lead before it holds only window-scope controls, the sidebar toggle and the workspace
 * switch (docs/desktop-2.0/module-1-shell/DESIGN.md §5), so with the sidebar docked the navigation and
 * the tabs start together over the main pane. In a compact window the toggles fold into one More menu, as
 * a too-narrow macOS toolbar folds its trailing items, so the tabs keep room for the active one (LC-D11).
 */
import { useEffect, useState, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { ContextMenu, type ContextMenuItem } from "../primitives/ContextMenu";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";

type NavProps = {
  labels: AppCopy;
  canGoBack: boolean;
  canGoForward: boolean;
  onBack: () => void;
  onForward: () => void;
};

/** Back and Forward. They stay in place when unavailable: focusable and labelled, but inert and muted. */
export function TitleNav({ labels, canGoBack, canGoForward, onBack, onForward }: NavProps) {
  return (
    <div className="toolbar-nav no-drag">
      <IconButton
        icon={<Icon name="back" />}
        label={labels.navBack}
        aria-disabled={!canGoBack}
        className={canGoBack ? "" : "is-inert"}
        onClick={() => {
          if (canGoBack) onBack();
        }}
      />
      <IconButton
        icon={<Icon name="forward" />}
        label={labels.navForward}
        aria-disabled={!canGoForward}
        className={canGoForward ? "" : "is-inert"}
        onClick={() => {
          if (canGoForward) onForward();
        }}
      />
    </div>
  );
}

type Props = {
  /** Back and Forward (TitleNav), before the tabs. */
  nav?: ReactNode;
  tabs?: ReactNode;
  /** A compact window (AppShell's ShellSize): the view toggles fold into the More menu. */
  compact?: boolean;
  /** A thread's conversation is in front: its changes can stand beside it. */
  changesAvailable: boolean;
  changesOpen: boolean;
  inspectorAvailable: boolean;
  inspectorOpen: boolean;
  terminalOpen: boolean;
  labels: AppCopy;
  onOpenPalette: () => void;
  onToggleChanges: () => void;
  onToggleInspector: () => void;
  onToggleTerminal: () => void;
};

export function WorkspaceTopbar({
  nav,
  tabs,
  compact = false,
  changesAvailable,
  changesOpen,
  inspectorAvailable,
  inspectorOpen,
  terminalOpen,
  labels,
  onOpenPalette,
  onToggleChanges,
  onToggleInspector,
  onToggleTerminal,
}: Props) {
  const [moreAt, setMoreAt] = useState<{ x: number; y: number } | null>(null);
  const toggles: ContextMenuItem[] = [
    { id: "terminal", label: labels.terminalToggle, icon: "shell", keys: "⌃`", checked: terminalOpen, toggle: true, run: onToggleTerminal },
    ...(changesAvailable
      ? [{ id: "changes", label: labels.changesView, icon: "changes" as const, keys: "⌘D", checked: changesOpen, toggle: true, run: onToggleChanges }]
      : []),
    ...(inspectorAvailable
      ? [{ id: "inspector", label: labels.inspector, icon: "panel" as const, keys: "⌘I", checked: inspectorOpen, toggle: true, run: onToggleInspector }]
      : []),
  ];
  // One toggle alone stays a button: a menu in its place would save no room.
  const fold = compact && toggles.length > 1;
  // A window that widens with the menu open closes it, so it cannot reappear on the next narrowing.
  useEffect(() => {
    if (!fold) setMoreAt(null);
  }, [fold]);
  return (
    <div className="toolbar-main">
      {nav}
      {tabs}
      <div className="toolbar-spacer" aria-hidden="true" />
      <div className="toolbar-actions no-drag">
        <IconButton icon={<Icon name="search" />} label={`${labels.commandPalette} ⌘K`} aria-keyshortcuts="Meta+K Control+K" onClick={onOpenPalette} />
        {fold ? (
          <IconButton
            icon={<Icon name="more" />}
            label={labels.toolbarMore}
            aria-haspopup="menu"
            aria-expanded={moreAt !== null}
            onClick={(event) => {
              // Anchored at the button's right edge: the menu opens leftwards, its edge under the button's.
              const rect = event.currentTarget.getBoundingClientRect();
              setMoreAt({ x: rect.right, y: rect.bottom });
            }}
          />
        ) : (
          <>
            <IconButton icon={<Icon name="shell" />} label={`${labels.terminalToggle} ⌃\``} active={terminalOpen} aria-keyshortcuts="Control+Backquote" onClick={onToggleTerminal} />
            {changesAvailable && (
              <IconButton icon={<Icon name="changes" />} label={`${labels.changesView} ⌘D`} active={changesOpen} aria-keyshortcuts="Meta+D Control+D" onClick={onToggleChanges} />
            )}
            {inspectorAvailable && (
              <IconButton icon={<Icon name="panel" />} label={`${labels.inspector} ⌘I`} active={inspectorOpen} aria-keyshortcuts="Meta+I Control+I" onClick={onToggleInspector} />
            )}
          </>
        )}
      </div>
      <ContextMenu open={fold && moreAt !== null} at={moreAt ?? { x: 0, y: 0 }} label={labels.toolbarMore} items={toggles} onClose={() => setMoreAt(null)} />
    </div>
  );
}

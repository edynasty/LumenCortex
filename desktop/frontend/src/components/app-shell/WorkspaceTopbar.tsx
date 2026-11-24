/*
 * The title row's two workspace segments. TitleNav (Back and Forward) goes at the end of the row's
 * lead, right before the tabs; WorkspaceTopbar is the rest: the tabs, the drag spacer, and the
 * palette, terminal and activity-panel buttons.
 */
import type { ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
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
  tabs?: ReactNode;
  inspectorAvailable: boolean;
  inspectorOpen: boolean;
  terminalOpen: boolean;
  labels: AppCopy;
  onOpenPalette: () => void;
  onToggleInspector: () => void;
  onToggleTerminal: () => void;
};

export function WorkspaceTopbar({
  tabs,
  inspectorAvailable,
  inspectorOpen,
  terminalOpen,
  labels,
  onOpenPalette,
  onToggleInspector,
  onToggleTerminal,
}: Props) {
  return (
    <div className="toolbar-main">
      {tabs}
      <div className="toolbar-spacer" aria-hidden="true" />
      <div className="toolbar-actions no-drag">
        <IconButton icon={<Icon name="search" />} label={`${labels.commandPalette} ⌘K`} aria-keyshortcuts="Meta+K Control+K" onClick={onOpenPalette} />
        <IconButton icon={<Icon name="shell" />} label={`${labels.terminalToggle} ⌃\``} active={terminalOpen} aria-keyshortcuts="Control+Backquote" onClick={onToggleTerminal} />
        {inspectorAvailable && (
          <IconButton icon={<Icon name="panel" />} label={`${labels.inspector} ⌘I`} active={inspectorOpen} aria-keyshortcuts="Meta+I Control+I" onClick={onToggleInspector} />
        )}
      </div>
    </div>
  );
}

/*
 * The title row while the IDE is in front (docs/desktop-2.0/DESIGN_DECISIONS.md LC-D03): no tabs (the
 * IDE's tabs belong to its editor groups) but a command center, as in VS Code, between two drag zones.
 * It names what the IDE works on, the project and its checkout, so the target of every file action is
 * always on screen; a click opens Go to File. The window's actions keep their places at the end, the
 * Agent panel's toggle last, above the panel (module-3-ide/DESIGN.md §1).
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { keysFor } from "../../workbench/commands/default-keybindings";
import { chordLabel } from "../../workbench/commands/keymap";
import { baseName } from "../../workbench/ide/resources";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import "./ide.css";

type Props = {
  workspace: string;
  terminalOpen: boolean;
  agentPanelOpen: boolean;
  labels: AppCopy;
  onQuickOpen: () => void;
  onOpenPalette: () => void;
  onToggleTerminal: () => void;
  onToggleAgentPanel: () => void;
};

export function IdeTopbar({ workspace, terminalOpen, agentPanelOpen, labels, onQuickOpen, onOpenPalette, onToggleTerminal, onToggleAgentPanel }: Props) {
  const chord = keysFor("ide.quickOpen")[0];
  const keys = chord ? chordLabel(chord) : "";
  const project = baseName(workspace) || workspace;
  return (
    <div className="toolbar-main">
      <div className="ide-topbar-lead" aria-hidden="true" />
      <button
        type="button"
        className="command-center no-drag"
        aria-label={`${labels.ideQuickOpen}: ${project}, ${labels.ideCheckoutTarget}: ${labels.scmCheckout}`}
        aria-keyshortcuts="Meta+P Control+P"
        title={`${labels.ideQuickOpen} ${keys}\n${workspace}`}
        onClick={onQuickOpen}
      >
        <Icon name="search" size={14} />
        <span className="command-center-name">{project}</span>
        <span className="command-center-target">{labels.scmCheckout}</span>
        {keys ? <span className="kbd" aria-hidden="true">{keys}</span> : null}
      </button>
      <div className="toolbar-spacer" aria-hidden="true" />
      <div className="toolbar-actions no-drag">
        {/* The command center already searches files here, so the palette shows its commands glyph. */}
        <IconButton icon={<Icon name="command" />} label={`${labels.commandPalette} ⌘K`} aria-keyshortcuts="Meta+K Control+K" onClick={onOpenPalette} />
        <IconButton icon={<Icon name="shell" />} label={`${labels.terminalToggle} ⌃\``} active={terminalOpen} aria-keyshortcuts="Control+Backquote" onClick={onToggleTerminal} />
        <IconButton
          icon={<Icon name="panel" />}
          label={`${labels.agentPanelToggle} ⌘I`}
          active={agentPanelOpen}
          aria-keyshortcuts="Meta+I Control+I Alt+Meta+B"
          onClick={onToggleAgentPanel}
        />
      </div>
    </div>
  );
}

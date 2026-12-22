/*
 * The title row's mode switch (DESIGN_DECISIONS RC-CHG-03) with what hangs from it: the Agents
 * workspace's Focus Pulse, taken from the sidebar's "Needs you" group, and the inbox its badge opens
 * (module-2-agents DESIGN §5). A badge belongs to the mode not in front, so any switch closes the inbox.
 */
import { useEffect, useMemo, useState, type ReactNode } from "react";
import type { SidebarGroup } from "../components/sidebar/Sidebar";
import type { AppCopy } from "../lib/i18n/app-copy";
import { keysFor } from "../workbench/commands/default-keybindings";
import { chordLabel } from "../workbench/commands/keymap";
import { ModeSwitch } from "../workbench/mode/ModeSwitch";
import { agentPulseItems, PULSE_ORDER, summarizePulse, type ModePulse } from "../workbench/pulse/focus-pulse";
import { workbench } from "../workbench/store/store";
import type { WorkbenchMode } from "../workbench/store/types";

/**
 * The open inbox: the badge button it hangs from, how to close it, and where the focus goes back to
 * (the badge, or the checked segment once the badge has gone because everything was handled).
 */
export type InboxRequest = { mode: WorkbenchMode; anchor: HTMLElement; onClose: () => void; returnFocus: () => void };

type Props = {
  mode: WorkbenchMode;
  compact: boolean;
  labels: AppCopy;
  /** The sidebar's "Needs you" group: the Agents workspace's waiting threads. */
  attention?: SidebarGroup;
  /** The inbox, rendered while it is open (it portals itself out of the title row). */
  renderInbox?: (inbox: InboxRequest) => ReactNode;
};

const shortcut = (command: "workbench.mode.agents" | "workbench.mode.ide") => {
  const chord = keysFor(command)[0];
  return chord ? chordLabel(chord) : "";
};

export function TitleModeSwitch({ mode, compact, labels, attention, renderInbox }: Props) {
  const [inbox, setInbox] = useState<{ mode: WorkbenchMode; anchor: HTMLElement } | null>(null);
  useEffect(() => setInbox(null), [mode]);

  const agentsPulse = useMemo(() => summarizePulse(agentPulseItems((attention?.sessions ?? []).map((thread) => ({
    id: thread.session.id, title: thread.title, status: thread.session.status, active: thread.active,
  }))), "agents"), [attention]);
  const pulseText = (pulse: ModePulse) => labels.modePulse(pulse.total, PULSE_ORDER
    .filter((kind) => pulse.counts[kind] > 0)
    .map((kind) => labels.pulseKinds[kind](pulse.counts[kind]))
    .join(labels.pulseJoin));

  return (
    <>
      <ModeSwitch
        mode={mode}
        compact={compact}
        labels={{
          group: labels.modeGroup, agents: labels.modeAgents, ide: labels.modeIde, pulse: pulseText,
          views: { agents: labels.modeAgentsView, ide: labels.modeIdeView },
          pulseOpen: (name, pulse) => labels.inboxOpen(name, pulseText(pulse)),
        }}
        shortcuts={{ agents: shortcut("workbench.mode.agents"), ide: shortcut("workbench.mode.ide") }}
        keyshortcuts={{ agents: "Control+Meta+1", ide: "Control+Meta+2" }}
        pulse={{ agents: agentsPulse }}
        onChange={(next) => workbench.dispatch({ type: "setMode", mode: next })}
        onOpenPulse={renderInbox ? (next, anchor) => {
          if (!inbox) {
            setInbox({ mode: next, anchor });
            return;
          }
          // The badge closes the list it opened, and the focus that list held goes back to it: WebKit
          // does not focus a button it clicks, so the row is removed under the keyboard's feet.
          setInbox(null);
          requestAnimationFrame(() => returnFocus(anchor));
        } : undefined}
        pulseOpen={inbox?.mode ?? null}
      />
      {inbox && renderInbox?.({ ...inbox, onClose: () => setInbox(null), returnFocus: () => returnFocus(inbox.anchor) })}
    </>
  );
}

function returnFocus(badge: HTMLElement) {
  if (badge.isConnected) badge.focus();
  else document.querySelector<HTMLElement>('.mode-switch [role="radio"][aria-checked="true"]')?.focus();
}

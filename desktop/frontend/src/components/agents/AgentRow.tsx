import type { ReactNode } from "react";
import { agentName } from "../../app/agent-catalog";
import type { AppCopy, Locale } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { AgentEntry } from "../../types";
import { Button } from "../primitives/Button";
import { Dialog } from "../primitives/Dialog";
import { Icon } from "../primitives/Icon";
import { ExpandRow } from "../settings/ExpandRow";
import { settingsCopy } from "../settings/settings-copy";

/** One agent of the catalog; it opens to its editor. */
export function AgentRow({ labels, agent, open, unsaved, onToggle, children }: {
  labels: AppCopy;
  agent: AgentEntry;
  open: boolean;
  unsaved: boolean;
  onToggle: () => void;
  children: ReactNode;
}) {
  return (
    <ExpandRow
      open={open}
      current={open}
      dimmed={agent.disabled}
      unsaved={unsaved ? labels.draftUnsaved : undefined}
      onToggle={onToggle}
      tile={<Icon name={agent.policy === "read-only" ? "discussion" : "agents"} size={15} />}
      title={agentName(agent, labels)}
      badges={!agent.builtin && agent.source === "workspace" && <span className="badge">{labels.agentsSourceWorkspace}</span>}
      meta={agent.description}
      state={agent.disabled && <span className="setting-state">{labels.disabled}</span>}
    >
      {children}
    </ExpandRow>
  );
}

export function AgentDeleteDialog({ open, locale, labels, name, disabled, onConfirm, onClose }: {
  open: boolean;
  locale: Locale;
  labels: AppCopy;
  name: string;
  disabled: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <Dialog
      open={open}
      title={fill(settingsCopy[locale].deleteNamed, { name })}
      description={labels.agentsDeleteBody}
      closeLabel={labels.agentsDeleteCancel}
      onOpenChange={(next) => !next && onClose()}
      footer={
        <>
          <Button size="sm" variant="secondary" onClick={onClose}>{labels.agentsDeleteCancel}</Button>
          <Button size="sm" variant="danger" disabled={disabled} onClick={onConfirm}>{labels.agentsDeleteConfirm}</Button>
        </>
      }
    />
  );
}

import type { KeyboardEvent } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { TerminalInstance } from "./useTerminalInstances";

type Props = {
  instances: TerminalInstance[];
  active: number;
  /** Shows a tab; `takeKeyboard` moves the keyboard into its shell (a click, Enter), not arrow keys. */
  onSelect: (key: number, takeKeyboard: boolean) => void;
  onClose: (key: number) => void;
  labels: AppCopy;
};

/**
 * The terminal tabs in the panel header (DT-03g), shown once there is more than one terminal, as VS
 * Code hides its tab list for a single one. One tab stop: arrows, Home and End move along the tabs,
 * Delete ends the focused tab's shell, and each tab's close button is for the pointer.
 */
export function TerminalTabs({ instances, active, onSelect, onClose, labels }: Props) {
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (event.key === "Delete") {
      event.preventDefault();
      onClose(instances[index].key);
      return;
    }
    const last = instances.length - 1;
    const target =
      event.key === "ArrowRight" ? (index === last ? 0 : index + 1)
      : event.key === "ArrowLeft" ? (index === 0 ? last : index - 1)
      : event.key === "Home" ? 0
      : event.key === "End" ? last
      : -1;
    if (target < 0) return;
    event.preventDefault();
    const key = instances[target].key;
    onSelect(key, false);
    document.getElementById(`terminal-tab-${key}`)?.focus();
  };

  return (
    <div className="terminal-tabs" role="tablist" aria-label={labels.terminalTabs}>
      {instances.map((instance, index) => {
        const on = instance.key === active;
        const exited = instance.status === "exited";
        const name = fill(labels.terminalTabLabel, { ordinal: instance.ordinal, checkout: instance.checkout.name });
        return (
          <span key={instance.key} className={`terminal-tab${on ? " is-on" : ""}${exited ? " is-exited" : ""}`}>
            <button
              type="button"
              role="tab"
              id={`terminal-tab-${instance.key}`}
              className="terminal-tab-select"
              aria-selected={on}
              aria-controls={`terminal-view-${instance.key}`}
              tabIndex={on ? 0 : -1}
              title={instance.checkout.path}
              onClick={() => onSelect(instance.key, true)}
              onKeyDown={(event) => onKeyDown(event, index)}
            >
              <Icon name={instance.checkout.key === "" ? "local" : "worktree"} size={11} />
              <span className="terminal-tab-name">{name}</span>
              {exited ? <span className="terminal-tab-state"> {labels.terminalTabExited}</span> : null}
            </button>
            <IconButton
              size="sm"
              disabled={instance.managedGeneration !== undefined && instance.status === "starting"}
              className="terminal-tab-close"
              tabIndex={-1}
              label={fill(labels.terminalTabClose, { name })}
              icon={<Icon name="close" size={11} />}
              onClick={() => onClose(instance.key)}
            />
          </span>
        );
      })}
    </div>
  );
}

import { useEffect, useId, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { TerminalTabs } from "../terminal/TerminalTabs";
import { TerminalView } from "../terminal/TerminalView";
import type { StartTerminal, TerminalCheckout, TerminalTrust } from "../terminal/types";
import { MAX_TERMINALS, mayTakeFocus, useTerminalInstances, type ExistingTerminal, type TerminalFocusGuard } from "../terminal/useTerminalInstances";
import { TerminalActions, TerminalChooser, TerminalHead, TerminalTools } from "../terminal/TerminalTools";
import { terminalCopy } from "../terminal/terminal-copy";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";

type Props = {
  // The open workspace; its terminals are dropped and one new shell starts when it (or its generation) changes.
  workspace: string;
  /** The Host's workspace generation (app.go): a new one - reopening the same path too - has closed
   *  every shell of the old one, so its terminals are dropped as for another workspace. */
  workspaceGeneration?: number;
  workspaceOpen: boolean;
  /** Defined only for a daemon workspace, even when there are no existing terminals. */
  managed?: readonly ExistingTerminal[];
  /** The checkout the IDE works on: a new shell starts there. A shell never changes directory, so
   *  another checkout later only marks the running shell as not the IDE's. */
  checkout: TerminalCheckout;
  /** Starts a shell at the root of `checkout`; Core names the directory. */
  start: StartTerminal;
  /** The project's trust: a refused terminal offers it in place. */
  trust: TerminalTrust;
  // The bottom panel stays mounted while it is hidden, so every running command survives closing it;
  // the shown terminal is refitted when it is shown again.
  visible: boolean;
  /** Bumped when the person opens the panel: the shown terminal takes the keyboard. A workspace switch
   *  that reveals an already open panel does not bump it, so it does not steal focus. */
  focusRequest: number;
  /** Checked when a `focusRequest` is carried out: the person may have put focus elsewhere meanwhile. */
  focusGuard?: TerminalFocusGuard;
  /** Hides the panel; every shell keeps running. */
  onClose: () => void;
  /** The IDE panel's view tabs (module-4-debug DESIGN §3.12), in place of the "Terminal" title; the
   *  close button then closes the panel, not only the terminal. */
  title?: ReactNode;
  labels: AppCopy;
};

// Closing the panel keeps every shell; closing a tab ends only that shell, including the last one.
export default function TerminalPanel({ workspace, workspaceGeneration, workspaceOpen, managed, checkout, start, trust, visible, focusRequest, focusGuard, onClose, title, labels }: Props) {
  const terminals = useTerminalInstances({ workspace, generation: workspaceGeneration, open: workspaceOpen, managed }, { checkout, start });
  const { focusActive } = terminals;
  const addId = useId();
  const shown = terminals.instances.find((instance) => instance.key === terminals.active);

  useEffect(() => {
    if (focusRequest > 0) focusActive(true);
  }, [focusRequest, focusActive]);

  useEffect(() => {
    if (shown || !visible || !workspaceOpen) return;
    const add = document.getElementById(addId);
    const focus = terminals.focus;
    if (document.activeElement === document.body || (focus.guarded && mayTakeFocus(focus, focusGuard, add?.closest(".terminal-pane") ?? null))) {
      add?.focus();
    }
  }, [shown, visible, workspaceOpen, addId, terminals.focus, focusGuard]);

  const full = terminals.instances.length >= MAX_TERMINALS;
  const displayable = shown && shown.status !== "failed";
  return (
    <div className="terminal-pane" onKeyDownCapture={(event) => {
      // xterm consumes Tab and most function keys. Leave normal shell bindings alone.
      if (event.altKey && event.key === "F10" && !event.ctrlKey && !event.metaKey && !event.shiftKey) {
        event.preventDefault();
        event.stopPropagation();
        document.getElementById(shown ? `terminal-tab-${shown.key}` : addId)?.focus();
      }
    }}>
      <TerminalHead title={title} labels={labels} onClose={onClose}
        actions={visible && shown && (!managed || displayable) ? (
          <TerminalActions key={shown.key} shown={shown} labels={labels} restart={terminals.restart} checkout={checkout.name} />
        ) : null}>
        {shown && <TerminalTabs instances={terminals.instances} active={terminals.active} onSelect={terminals.select} onClose={terminals.close} labels={labels} />}
        {workspaceOpen && (
          <IconButton id={addId} size="sm"
            label={full ? fill(labels.terminalAddLimit, { max: MAX_TERMINALS }) : labels.terminalAdd}
            icon={<Icon name="plus" size={16} />} disabled={full} onClick={terminals.add} />
        )}
        {visible && shown && <TerminalChooser key={shown.key} instances={terminals.instances} shown={shown} onSelect={terminals.select} labels={labels} />}
        {shown && shown.checkout.key !== checkout.key && (
          <span className="terminal-drift" title={fill(labels.terminalNotIdeHint, { checkout: checkout.name })}>
            {labels.terminalNotIde}
          </span>
        )}
      </TerminalHead>
      <div className="terminal-body">
        {displayable && <TerminalTools shown={shown} labels={labels} />}
        {!shown && <p role="status" className="tp-pane-muted files-note">{workspaceOpen ? terminalCopy(labels).empty : labels.terminalNoWorkspace}</p>}
        {terminals.instances.map((instance) => (
          <TerminalView
            key={instance.key}
            instance={instance}
            active={instance.key === terminals.active}
            visible={visible}
            focus={terminals.focus}
            focusGuard={focusGuard}
            trust={trust}
            onUpdate={terminals.update}
            labels={labels}
          />
        ))}
      </div>
    </div>
  );
}

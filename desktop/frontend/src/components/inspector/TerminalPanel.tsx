import { useEffect, type ReactNode } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { TerminalTabs } from "../terminal/TerminalTabs";
import { TerminalView } from "../terminal/TerminalView";
import type { StartTerminal, TerminalCheckout, TerminalTrust } from "../terminal/types";
import { MAX_TERMINALS, useTerminalInstances, type ExistingTerminal, type TerminalFocusGuard } from "../terminal/useTerminalInstances";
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

// TerminalPanel holds the workspace's terminals (DT-03g): up to MAX_TERMINALS shells, one per tab, the
// first started with the panel. "+" adds a shell in the IDE's checkout; "New terminal" restarts the
// shown one there. Closing (collapsing) the panel keeps every shell; closing a tab ends its shell; a
// shell can only be ended by its tab while there are others, so the panel always has one.
export default function TerminalPanel({ workspace, workspaceGeneration, workspaceOpen, managed, checkout, start, trust, visible, focusRequest, focusGuard, onClose, title, labels }: Props) {
  const terminals = useTerminalInstances({ workspace, generation: workspaceGeneration, open: workspaceOpen, managed }, { checkout, start });
  const { focusActive } = terminals;

  useEffect(() => {
    if (focusRequest > 0) focusActive(true);
  }, [focusRequest, focusActive]);

  if (!workspaceOpen) {
    return <p className="tp-pane-muted files-note">{labels.terminalNoWorkspace}</p>;
  }

  const shown = terminals.instances.find((instance) => instance.key === terminals.active);
  const tabbed = terminals.instances.length > (managed ? 0 : 1);
  const full = terminals.instances.length >= MAX_TERMINALS;
  const startedIn = shown?.checkout ?? null;
  const drifted = startedIn !== null && startedIn.key !== checkout.key;
  return (
    <div className="terminal-pane">
      <header className="terminal-head">
        {title ?? <h4>{labels.terminal}</h4>}
        {tabbed ? (
          <TerminalTabs instances={terminals.instances} active={terminals.active} onSelect={terminals.select} onClose={terminals.close} labels={labels} />
        ) : null}
        {startedIn ? (
          <span className="terminal-checkout" title={startedIn.path}>
            <Icon name={startedIn.key === "" ? "local" : "worktree"} size={12} />
            <span className="terminal-checkout-name">{startedIn.name}</span>
            {drifted ? (
              <span className="terminal-drift" title={fill(labels.terminalNotIdeHint, { checkout: checkout.name })}>
                {labels.terminalNotIde}
              </span>
            ) : null}
          </span>
        ) : null}
        <span className="toolbar-spacer" />
        <IconButton
          size="sm"
          label={full ? fill(labels.terminalAddLimit, { max: MAX_TERMINALS }) : labels.terminalAdd}
          icon={<Icon name="plus" size={13} />}
          disabled={full}
          onClick={terminals.add}
        />
        {!managed ? <IconButton
          size="sm"
          label={labels.terminalNew}
          icon={<Icon name="refresh" size={13} />}
          // A new shell is for typing into: it takes the keyboard, as VS Code's "Create New Terminal" does.
          onClick={terminals.restart}
        /> : null}
        <IconButton size="sm" label={title ? `${labels.closePanel} ⌘J` : `${labels.terminalClose} ⌃\``} icon={<Icon name="close" size={14} />} onClick={onClose} />
      </header>
      {terminals.instances.map((instance) => (
        <TerminalView
          key={instance.key}
          instance={instance}
          active={instance.key === terminals.active}
          visible={visible}
          focus={terminals.focus}
          focusGuard={focusGuard}
          trust={trust}
          tabbed={tabbed}
          onUpdate={terminals.update}
          labels={labels}
        />
      ))}
    </div>
  );
}

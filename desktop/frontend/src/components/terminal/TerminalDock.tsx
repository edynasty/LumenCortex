import { useEffect, useRef, useState, type ComponentProps } from "react";
import { bridge, type ManagedTerminal } from "../../lib/bridge";
import { fill } from "../../lib/i18n/fill";
import { useWorkbenchState } from "../../workbench/store/store";
import TerminalPanel from "../inspector/TerminalPanel";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import type { ExistingTerminal } from "./useTerminalInstances";

type Props = Omit<ComponentProps<typeof TerminalPanel>, "managed">;
type Inventory = { existing: ExistingTerminal[] | undefined } | { error: string };

export default function TerminalDock(props: Props) {
  if (!props.workspaceOpen) return <TerminalPanel {...props} />;
  return <WorkspaceTerminals key={`${props.workspaceGeneration ?? 0}:${props.workspace}`} {...props} />;
}

function WorkspaceTerminals(props: Props) {
  const checkoutSession = useWorkbenchState().ide.checkout.session;
  const latest = useRef({ props, checkoutSession });
  latest.current = { props, checkoutSession };
  const [inventory, setInventory] = useState<Inventory>();
  const [revision, setRevision] = useState(0);
  const { labels } = props;

  useEffect(() => {
    let cancelled = false;
    const restore = ({ id, sessionId, cwdKind }: ManagedTerminal): ExistingTerminal => {
      const { props: { checkout, labels, workspace }, checkoutSession } = latest.current;
      if (cwdKind !== "session-worktree") return { id, checkout: { key: "", name: labels.scmCheckout, path: workspace } };
      return { id, checkout: sessionId === checkoutSession ? checkout : { key: sessionId ?? id, name: labels.terminalSessionCheckout, path: "" } };
    };
    void bridge.managedTerminals().then((items) => {
      if (!cancelled) setInventory({ existing: items?.map(restore) });
    }, (reason: unknown) => {
      if (!cancelled) setInventory({ error: String(reason) });
    });
    return () => { cancelled = true; };
  }, [revision]);

  if (inventory && "existing" in inventory) return <TerminalPanel {...props} managed={inventory.existing} />;
  return (
    <div className="terminal-pane">
      <header className="terminal-head">
        {props.title ?? <h4>{labels.terminal}</h4>}
        {inventory ? <button className="tp-btn" type="button" onClick={() => { setInventory(undefined); setRevision(revision + 1); }}>{labels.retry}</button> : null}
        <span className="toolbar-spacer" />
        <IconButton size="sm" label={labels.closePanel} icon={<Icon name="close" size={14} />} onClick={props.onClose} />
      </header>
      {inventory ? <p className="tp-pane-error" role="alert">{fill(labels.terminalListFailed, { reason: inventory.error })}</p>
        : <p className="tp-pane-muted files-note" role="status">{labels.terminalLoadingTerminals}</p>}
    </div>
  );
}

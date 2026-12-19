import { useEffect, useId, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { RecoveryCapabilities, RecoveryPlanEntry, RecoveryWriteVerb } from "../../types";
import { Button } from "../primitives/Button";
import { ChildRecoveryEvidence, ChildRecoveryDecision } from "./ChildRecoveryEvidence";
import "./child-recovery.css";

export type ChildRecoveryLabels = AppCopy["childRecovery"];
type Props = { generation: number; parentId: string; childId: string; labels: ChildRecoveryLabels };
const writes: readonly RecoveryWriteVerb[] = ["inspect", "review", "reconcile", "authorize", "recover"];

function RecoveryActions({ capabilities, labels }: { capabilities: RecoveryCapabilities | null | undefined; labels: ChildRecoveryLabels }) {
  const reasonId = useId();
  // The action-specific handshake statuses are displayed even though Desktop never submits writes.
  return (
    <div className="child-recovery-group">
      {capabilities?.transport === "embedded" && <p id={reasonId} className="tp-pane-muted">{labels.embedded}</p>}
      <ul className="child-recovery-actions">
        {writes.map((verb, index) => {
          const status = capabilities?.[verb];
          const usable = status?.supported && status.available && status.permitted;
          const detail = !status ? (capabilities === undefined ? labels.loading : labels.capabilityUnknown)
            : usable ? labels.desktopReadOnly : status.reason || labels.capabilityRefused;
          const detailId = `${reasonId}-${index}`;
          return (
            <li key={verb}>
              <Button disabled size="sm" aria-describedby={`${capabilities?.transport === "embedded" ? `${reasonId} ` : ""}${detailId}`}>
                {labels.actions[verb]}
              </Button>
              <span id={detailId} className="tp-pane-muted">{detail}</span>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function RecoveryReadout({ generation, parentId, childId, labels }: Props) {
  const [plan, setPlan] = useState<RecoveryPlanEntry | null>();
  const [failure, setFailure] = useState("");
  const [capabilities, setCapabilities] = useState<RecoveryCapabilities | null>();
  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const status = await bridge.recoveryChildCapabilityStatus(generation);
        if (!cancelled) setCapabilities(status);
      } catch {
        if (!cancelled) setCapabilities(null);
      }
    })();
    void (async () => {
      try {
        let cursor = "";
        do {
          const page = await bridge.recoveryChildPlan(generation, parentId, cursor);
          if (cancelled) return;
          const entry = page.entries.find((item) => item.childId === childId);
          if (entry) { setPlan(entry); return; }
          cursor = page.next ?? "";
        } while (cursor);
        setPlan(null);
      } catch (error) {
        if (!cancelled) setFailure(String(error));
      }
    })();
    return () => { cancelled = true; };
  }, [generation, parentId, childId]);

  const reason = plan?.reason;
  const planReasons: Readonly<Record<string, string>> = labels.planReasons;
  return (
    <>
      {failure ? <p className="tp-pane-error" role="alert">{labels.readError}: {failure}</p>
        : plan === undefined ? <p className="tp-pane-muted" role="status">{labels.loading}</p>
        : !plan ? <p className="tp-pane-muted">{labels.noPlan}</p>
        : <p className="tp-pane-muted">{reason && (planReasons[reason] ?? reason)}</p>}
      {plan?.faultRecoveriesRemaining !== undefined && (
        <p className="tp-pane-muted">{labels.faultRemaining}: {plan.faultRecoveriesRemaining}</p>
      )}
      <RecoveryActions capabilities={capabilities} labels={labels} />
      {plan?.subject ? <ChildRecoveryEvidence generation={generation} subject={plan.subject} labels={labels} />
        : plan && <p className="tp-pane-muted">{labels.noSubject}</p>}
      <ChildRecoveryDecision generation={generation} parentId={parentId} childId={childId} labels={labels} />
    </>
  );
}

export function ChildRecoveryPanel(props: Props) {
  const { generation, parentId, childId, labels } = props;
  const [open, setOpen] = useState(false);
  const [refresh, setRefresh] = useState(0);
  return (
    <details className="child-recovery" onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>{labels.title}</summary>
      {open && <div className="child-recovery-body">
        <Button size="sm" onClick={() => setRefresh((version) => version + 1)}>{labels.refresh}</Button>
        {/* Keyed by the owner so another generation, parent or child never sees this child's reads. */}
        <RecoveryReadout key={`${generation}\u0000${parentId}\u0000${childId}\u0000${refresh}`} {...props} />
      </div>}
    </details>
  );
}

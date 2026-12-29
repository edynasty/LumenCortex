import { useMemo, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { SessionRuntimeView } from "../../types";
import { ChangesPanel } from "../changes/ChangesPanel";
import { sessionChangesSource } from "../changes/useChanges";
import type { SendInstruction } from "../changes/useReviewSend";
import { DeliveryChecklist } from "./DeliveryChecklist";
import { useWorktreeHandoff } from "./useWorktreeHandoff";
import "./review.css";

type Props = {
  sessionId: string;
  external?: boolean;
  /** Core's durable session status: the checklist says "not run yet" for a session still created. */
  sessionStatus?: string;
  runtime: SessionRuntimeView;
  agentBusy: boolean;
  agentRunning: boolean;
  sendBlocked?: string;
  onSendInstruction: SendInstruction;
  labels: AppCopy;
  /** Opens a file in the IDE, in this session's checkout (CP-F09); absent where nothing can. */
  onOpenInIde?: (path: string, line?: number) => void;
};

/** A thread's Changes page: what is still missing before its work can be delivered, then the changes. */
export function ReviewWorkspace({ sessionId, external, sessionStatus, runtime, agentBusy, agentRunning, sendBlocked, onSendInstruction, labels, onOpenInIde }: Props) {
  // `revision` moves when the changes were acted on, `refreshKey` when something here changed the checkout.
  const [revision, setRevision] = useState(0);
  const [refreshKey, setRefreshKey] = useState(0);
  const refreshChanges = () => setRefreshKey((value) => value + 1);
  const source = useMemo(() => sessionChangesSource(sessionId), [sessionId]);

  // Only a recorded worktree offers worktree delivery; an unrecorded runtime keeps the non-worktree path it had.
  const deliveryKind = runtime.kind === "worktree" ? "worktree" : "local";
  const handoff = useWorktreeHandoff({
    sessionId,
    runtimeKind: deliveryKind,
    revision,
    agentRunning,
    appliedLabel: labels.handoffApplied,
    onAfterApply: async () => {
      setRevision((value) => value + 1);
      refreshChanges();
    },
  });

  return (
    <section className="changes-view">
      {!external && (
        <DeliveryChecklist
          sessionId={sessionId}
          runtimeKind={deliveryKind}
          sessionStatus={sessionStatus}
          revision={revision}
          running={agentRunning}
          busy={agentBusy}
          handoff={handoff}
          onRefreshView={refreshChanges}
          labels={labels}
        />
      )}
      <ChangesPanel
        variant="page"
        source={source}
        running={agentRunning}
        busy={agentBusy}
        labels={labels}
        refreshKey={refreshKey}
        onChanged={() => setRevision((value) => value + 1)}
        sendBlocked={sendBlocked}
        onSendInstruction={onSendInstruction}
        onOpenInIde={onOpenInIde}
      />
    </section>
  );
}

/*
 * A session that needs you, where it can be handled in place (module-2-agents DESIGN §5): the inbox and
 * the home page's "Needs you". A session stopped at a workflow gate names the gate and carries
 * "Approve and continue"; any other row only opens the session, where its recovery depends on why it
 * stopped.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import { Button } from "../primitives/Button";
import { Icon } from "../primitives/Icon";
import { SessionBriefRow } from "./SessionBriefRow";
import type { SessionRowView } from "./session-row-view";
import type { GateApprovals } from "./useGateApprovals";

type Props = {
  row: SessionRowView;
  gates?: GateApprovals;
  labels: AppCopy;
  onOpen: (sessionId: string) => void;
};

export function NeedsYouRow({ row, gates, labels, onOpen }: Props) {
  const gate = gates?.row(row.id);
  if (!gate) return <SessionBriefRow row={row} onOpen={onOpen} />;

  const failure = gate.failure && (gate.failure.unknown
    ? labels.gateStartUnknown
    : (gate.failure.approved ? labels.gateStartFailed : labels.gateApproveFailed)(gate.failure.message));
  const detail = gate.gate ? [row.parent, gate.gate.title, gate.more ? labels.gateMore(gate.more) : ""].filter(Boolean).join(" · ") : undefined;
  // With another human gate after this one, approving does not continue the run yet.
  const verb = gate.more ? labels.gateApprove : labels.gateApproveContinue;
  const text = gate.state === "idle" ? verb : labels.gateApproving;
  const action = gate.gate && (
    <Button
      size="sm"
      icon={<Icon name="checkmark" size={13} />}
      aria-disabled={gate.state !== "idle"}
      aria-label={labels.gateActionFor(text, gate.gate.title)}
      onClick={() => gate.state === "idle" && gates?.approve(row.id)}
    >
      {text}
    </Button>
  );
  return <SessionBriefRow row={row} onOpen={onOpen} detail={detail} alert={failure} action={action} leaving={gate.state === "done"} />;
}

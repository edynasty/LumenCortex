import type { AppCopy } from "../../lib/i18n/app-copy";
import type { TaskObligation } from "../../types";

export type ObligationLabels = Pick<
  AppCopy,
  "taskObligationWorkUnits" | "taskObligationGate" | "taskObligationWorkflow" | "taskObligationPendingApplication" | "taskObligationChecks" | "taskObligationTasks"
>;

/** What one of Core's obligations means, as the Task pane and the delivery checklist say it. */
export function obligationLabel(labels: ObligationLabels, obligation: TaskObligation): string {
  switch (obligation) {
    case "work_units": return labels.taskObligationWorkUnits;
    case "gate": return labels.taskObligationGate;
    case "workflow": return labels.taskObligationWorkflow;
    case "pending_application": return labels.taskObligationPendingApplication;
    case "checks": return labels.taskObligationChecks;
    case "tasks": return labels.taskObligationTasks;
    default: return obligation;
  }
}

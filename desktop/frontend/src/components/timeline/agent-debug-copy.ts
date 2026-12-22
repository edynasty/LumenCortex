/*
 * The words of Agent execution debugging (module-4-debug DESIGN §2.4): a boundary, why the run
 * stopped there, and a pause point. A boundary this build does not describe is Core's event name.
 */
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { PausePoint } from "../../lib/agent-pause-points";
import { fill } from "../../lib/i18n/fill";

export function boundaryWord(event: string, labels: AppCopy): string {
  switch (event) {
    case "BeforeModelCall": return labels.dbgEventBeforeModelCall;
    case "AfterModelCall": return labels.dbgEventAfterModelCall;
    case "BeforeToolCall": return labels.dbgEventBeforeToolCall;
    case "AfterToolCall": return labels.dbgEventAfterToolCall;
    case "ToolFailure": return labels.dbgEventToolFailure;
    case "PermissionDenied": return labels.dbgEventPermissionDenied;
    case "BeforeSubagentStart": return labels.dbgEventBeforeSubagentStart;
    case "AfterSubagentEnd": return labels.dbgEventAfterSubagentEnd;
    case "WorkflowTransition": return labels.dbgEventWorkflowTransition;
    case "BeforeDelivery": return labels.dbgEventBeforeDelivery;
    default: return event;
  }
}

/** "Every time before a tool call · only read_file". */
export function pausePointText(point: Pick<PausePoint, "event" | "tool">, labels: AppCopy): string {
  const every = fill(labels.dbgPointEvery, { event: boundaryWord(point.event, labels) });
  return point.tool ? `${every} · ${fill(labels.dbgPointOnly, { tool: point.tool })}` : every;
}

/**
 * Why the run stopped. Core's reason is `pause` (a pause request, pause-at-start included), a step
 * mode, or the id of the breakpoint that matched; an id this machine did not set is said to be one.
 */
export function pauseReasonWord(reason: string | undefined, points: PausePoint[], labels: AppCopy): string {
  switch (reason) {
    case undefined:
    case "": return "";
    case "pause": return labels.dbgReasonPause;
    case "step_agent": return labels.dbgReasonStepAgent;
    case "step_model": return labels.dbgReasonStepModel;
    case "step_tool": return labels.dbgReasonStepTool;
    case "step_turn": return labels.dbgReasonStepTurn;
    default: {
      const point = points.find((row) => row.id === reason);
      return point ? fill(labels.dbgReasonPoint, { point: pausePointText(point, labels) }) : labels.dbgReasonOtherPoint;
    }
  }
}

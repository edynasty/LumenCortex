import type { AppCopy } from "../../lib/i18n/app-copy";
import type { Health, RuntimeEvent, SessionCheckpoint } from "../../types";
import { ContextInspector } from "./ContextInspector";
import { InspectorRow, InspectorSection } from "./Section";
import { TaskStatePanel } from "./TaskStatePanel";

const CHECKPOINTS_SHOWN = 10;

function bytes(value = 0) {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`;
  if (value < 1024 * 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MB`;
  return `${(value / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

type Props = {
  sessionId: string;
  running: boolean;
  events: RuntimeEvent[];
  checkpoints: SessionCheckpoint[];
  labels: AppCopy;
  /** Opens a checkout file of the session in the IDE (a context source, CP-F08 §6.4). */
  onOpenSource?: (path: string) => void;
};

// The Context pane (page id "window"): what the thread keeps in view. The message window and its reset
// (Task State), Core's context graph (ContextInspector), and the session's recent checkpoints. Core does
// not report how the model's token window is used yet (CORE-REQ-16a), so no usage bar is drawn; the host's
// working memory is not the context window and lives on the Run page (HostMemorySection).
export function WindowPane({ sessionId, running, events, checkpoints, labels, onOpenSource }: Props) {
  const recent = checkpoints.slice(-CHECKPOINTS_SHOWN).reverse();
  return (
    <div className="tp-pane">
      <TaskStatePanel pane="window" sessionId={sessionId} running={running} events={events} labels={labels} />
      <p className="tp-pane-muted">{labels.ctxTokenWindowUnsupported}</p>

      <ContextInspector sessionId={sessionId} events={events} labels={labels} onOpenSource={onOpenSource} />

      <InspectorSection
        title={labels.inspectorCheckpoints}
        badge={recent.length > 0 && <span className="tp-pane-count">{recent.length}</span>}
      >
        {recent.length === 0 ? (
          <p className="tp-pane-muted">{labels.inspectorNoCheckpoints}</p>
        ) : (
          <ol className="checkpoint-list">
            {recent.map((item) => (
              <li key={`${item.sessionId}:${item.seq}`}>
                <span className="num">#{item.seq}</span>
                <span className="mono">{item.reason}</span>
                <span className="tp-pane-muted">
                  {new Date(item.at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}
                </span>
              </li>
            ))}
          </ol>
        )}
      </InspectorSection>
    </div>
  );
}

/** The desktop host's working memory against its budget (Health), on the Run page: not the context window. */
export function HostMemorySection({ health, pressure, labels }: { health?: Health; pressure: number; labels: AppCopy }) {
  const value = Math.round(Math.min(100, Math.max(0, pressure)));
  return (
    <InspectorSection title={labels.hostMemory}>
      <p className="tp-pane-muted">{labels.hostMemoryHint}</p>
      <InspectorRow label={labels.workingMemory} mono>{bytes(health?.usedBytes)}</InspectorRow>
      <InspectorRow label={labels.softBudget} mono>{bytes(health?.budget.softBytes)}</InspectorRow>
      <InspectorRow label={labels.hardBudget} mono>{bytes(health?.budget.hardBytes)}</InspectorRow>
      <InspectorRow label={labels.maxAgents}>{health?.budget.maxAgents ?? "—"}</InspectorRow>
      <div className="memory-meter" role="progressbar" aria-label={labels.hostMemory} aria-valuenow={value} aria-valuemin={0} aria-valuemax={100}>
        <span style={{ width: `${value}%` }} />
      </div>
    </InspectorSection>
  );
}

import { useId, useMemo, useState, type ReactNode } from "react";
import { presentError } from "../../lib/error-presentation";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { RuntimeKind, WorktreeHandoffPlan } from "../../types";
import { Icon } from "../primitives/Icon";
import type { IconName } from "../primitives/icons";
import { IconButton } from "../primitives/IconButton";
import { fill } from "../../lib/i18n/fill";
import { conclusionCounts, deliveryItems, type Conclusion, type DeliveryItem, type Read } from "./delivery-model";
import { useDeliveryReads } from "./useDeliveryReads";
import type { useWorktreeHandoff } from "./useWorktreeHandoff";
import { HandoffApplyButton } from "./WorktreeHandoffCard";

type Props = {
  sessionId: string;
  runtimeKind: RuntimeKind;
  sessionStatus?: string;
  /** The Changes view's reload counter. */
  revision: number;
  running: boolean;
  /** The composer or the view is busy: Apply waits. */
  busy: boolean;
  handoff: ReturnType<typeof useWorktreeHandoff>;
  /** Re-reads the view the checklist sits in (its file list), so the two never disagree after a refresh. */
  onRefreshView?: () => void;
  labels: AppCopy;
};

const GLYPH: Record<Conclusion, IconName> = { met: "done", unmet: "unmet", unknown: "unknown", na: "notApplicable" };
const ORDER = ["met", "unmet", "unknown", "na"] as const;

function word(labels: AppCopy, conclusion: Conclusion): string {
  if (conclusion === "met") return labels.deliveryMet;
  if (conclusion === "unmet") return labels.deliveryUnmet;
  if (conclusion === "unknown") return labels.deliveryUnknown;
  return labels.deliveryNa;
}

// Folded to its summary line (CP-F04): the person's last choice, for every session in this window, so the
// diff keeps the room they gave it while they move between threads.
let foldedChoice = false;

function handoffRead(handoff: Props["handoff"]): Read<WorktreeHandoffPlan> {
  if (handoff.readError) return { state: "error", error: handoff.readError };
  return handoff.plan ? { state: "ok", value: handoff.plan } : { state: "loading" };
}

/**
 * The delivery checklist (module-2-agents DESIGN §7): whether this session's work can be delivered and
 * what is still missing, each conclusion from one Core report with that report named. It replaces the
 * Changes view's handoff strip, conflict banner and check summary; Apply lives on the handoff item.
 */
export function DeliveryChecklist({ sessionId, runtimeKind, sessionStatus, revision, running, busy, handoff, onRefreshView, labels }: Props) {
  const titleId = useId();
  const listId = useId();
  const [folded, setFolded] = useState(foldedChoice);
  const fold = (next: boolean) => {
    foldedChoice = next;
    setFolded(next);
  };
  const { reads, refresh } = useDeliveryReads({ sessionId, runtimeKind, revision, running });
  const present = (error: string) => presentError(labels, error);
  const items = deliveryItems({ sessionId, runtimeKind, sessionStatus, ...reads, handoff: handoffRead(handoff) }, labels, present);
  const counts = conclusionCounts(items);
  const summary = ORDER.filter((conclusion) => counts[conclusion] > 0)
    .map((conclusion) => `${word(labels, conclusion)} ${counts[conclusion]}`)
    .join(" · ");
  // What the person opened or closed, for this session only; otherwise an item shows its details when it
  // is not met or is unknown.
  const [toggled, setToggled] = useState<{ sessionId: string; open: Record<string, boolean> }>({ sessionId, open: {} });
  const open = useMemo(() => (toggled.sessionId === sessionId ? toggled.open : {}), [toggled, sessionId]);
  const toggle = (id: string, next: boolean) => setToggled({ sessionId, open: { ...open, [id]: next } });

  // A borrowed worktree's commits belong to the session that owns it; Core refuses Apply for a
  // borrower, so no button is offered even when the plan says canApply.
  const borrowed = reads.worktree.state === "ok" && reads.worktree.value.role === "borrower";
  // No commits, nothing Apply could ever do: the row says so, and no dead button sits beside it.
  const applyAction = !borrowed && handoff.plan && handoff.plan.commits.length > 0 ? (
    <HandoffApplyButton
      enabled={handoff.plan.canApply && !handoff.loading && !handoff.readError}
      busy={handoff.busy || busy || running}
      labels={{ apply: labels.handoffApply, confirmTitle: labels.handoffConfirmTitle, confirmBody: labels.handoffConfirmBody, cancel: labels.cancel }}
      onApply={handoff.apply}
    />
  ) : null;
  const applyNote = handoff.applyError ? (
    <p className="delivery-note is-error" role="alert">{fill(labels.deliveryApplyFailed, { error: present(handoff.applyError) })}</p>
  ) : handoff.notice ? (
    <p className="delivery-note" role="status">{labels.handoffApplied}: {handoff.notice}</p>
  ) : null;

  return (
    <section className={`delivery${folded ? " is-folded" : ""}`} aria-labelledby={titleId}>
      <header className="delivery-head">
        <Icon name="apply" size={14} />
        <h2 id={titleId}>{labels.deliveryTitle}</h2>
        {summary && <span className="delivery-counts">{summary}</span>}
        {running && <span className="delivery-running">{labels.deliveryRunning}</span>}
        <span className="delivery-spacer" />
        {/* Folded, Apply stays one press away on the summary line. */}
        {folded && applyAction}
        <IconButton
          size="sm"
          icon={<Icon name="refresh" size={13} />}
          label={labels.deliveryRefresh}
          onClick={() => {
            refresh();
            void handoff.refresh();
            onRefreshView?.();
          }}
        />
        <IconButton
          size="sm"
          icon={<Icon name={folded ? "expand" : "collapse"} size={13} />}
          label={folded ? labels.deliveryExpand : labels.deliveryCollapse}
          aria-expanded={!folded}
          aria-controls={listId}
          onClick={() => fold(!folded)}
        />
      </header>
      {folded && applyNote}
      <ul className="delivery-list" id={listId} hidden={folded}>
        {items.map((entry) => (
          <DeliveryRow
            key={entry.id}
            item={entry}
            expanded={open[entry.id] ?? (entry.conclusion === "unmet" || entry.conclusion === "unknown")}
            onToggle={(next) => toggle(entry.id, next)}
            labels={labels}
            action={entry.id === "handoff" ? applyAction : null}
            note={entry.id === "handoff" ? applyNote : null}
          />
        ))}
      </ul>
    </section>
  );
}

type RowProps = {
  item: DeliveryItem;
  expanded: boolean;
  onToggle: (next: boolean) => void;
  labels: AppCopy;
  action: ReactNode;
  note: ReactNode;
};

function DeliveryRow({ item, expanded, onToggle, labels, action, note }: RowProps) {
  const detailsId = useId();
  const hasDetails = item.details.length > 0;
  return (
    <li className={`delivery-row is-${item.conclusion ?? "loading"}`}>
      <div className="delivery-line">
        <span className="delivery-glyph">
          <Icon name={item.conclusion ? GLYPH[item.conclusion] : "idle"} size={14} />
        </span>
        <span className="delivery-label">{item.label}</span>
        <span className="delivery-verdict">
          {item.conclusion && <strong>{word(labels, item.conclusion)}</strong>}
          <span className="delivery-text" title={item.text}>{item.text}</span>
        </span>
        <span className="delivery-source" title={item.source}>{item.source}</span>
        <span className="delivery-actions">
          {action}
          {hasDetails && (
            <IconButton
              size="sm"
              icon={<Icon name={expanded ? "collapse" : "expand"} size={13} />}
              label={fill(expanded ? labels.deliveryHideDetails : labels.deliveryShowDetails, { item: item.label })}
              aria-expanded={expanded}
              aria-controls={detailsId}
              onClick={() => onToggle(!expanded)}
            />
          )}
        </span>
      </div>
      {note}
      {hasDetails && expanded && (
        <ul className="delivery-details" id={detailsId}>
          {item.details.map((detail) => (
            <li key={detail.key} className={`tone-${detail.tone}`}>
              <span className="delivery-dot" aria-hidden />
              <span className={detail.mono ? "delivery-detail-text mono" : "delivery-detail-text"} title={detail.title ?? detail.text}>{detail.text}</span>
              {detail.meta && <span className="delivery-meta">{detail.meta}</span>}
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

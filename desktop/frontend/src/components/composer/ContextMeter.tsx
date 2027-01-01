import { createContext, useContext, useEffect, useId, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { useContextOwnerEpoch } from "../../lib/context-graph-store";
import type { Conversation } from "../../app/hooks/useConversation";
import type { AgentEffort, Message, RuntimeEvent, Session } from "../../types";
import { ContextWindow, useContextWindow, windowOccupancy } from "../inspector/SessionAuthoritySections";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { RegionErrorBanner } from "../primitives/ContributionBoundary";
import { Icon } from "../primitives/Icon";
import { SessionStats } from "./SessionStats";
import "./composer-status.css";

type Status = {
  session?: Session; events: RuntimeEvent[]; messages?: Message[]; configKey: string; trusted?: boolean;
  fast: Conversation["fast"]; onOpenContext?: () => void;
};
export const ComposerStatus = createContext<Status | null>(null);
const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });

function ContextRing({ value }: { value?: number }) {
  const used = value != null ? Math.min(100, Math.max(0, value * 100)) : undefined;
  return <svg width="18" height="18" viewBox="0 0 20 20" aria-hidden="true" className="context-ring" fill="none" strokeWidth="2.5">
    <circle cx="10" cy="10" r="7.5" stroke="currentColor" opacity={used == null ? .7 : .28} strokeDasharray={used == null ? "4 2" : undefined} />
    {used != null && used > 0 && <circle cx="10" cy="10" r="7.5" pathLength="100" transform="rotate(-90 10 10)"
      stroke={used >= 95 ? "var(--bad)" : used >= 80 ? "var(--warn)" : "currentColor"} strokeDasharray={`${used} 100`} />}
  </svg>;
}

type MeterProps = { labels: AppCopy; nextEffort?: AgentEffort | "" };

export function ContextMeter(props: MeterProps) {
  const status = useContext(ComposerStatus);
  const epoch = useContextOwnerEpoch();
  return status?.session ? <Meter key={`${epoch}:${status.session.id}`} status={status} session={status.session} {...props} /> : null;
}

function Meter({ status, session, labels, nextEffort }: MeterProps & { status: Status; session: Session }) {
  const [mode, setMode] = useState<"closed" | "preview" | "pinned">("closed");
  const open = mode !== "closed";
  const timer = useRef<number | undefined>(undefined);
  const anchor = useRef<HTMLSpanElement>(null);
  const id = useId();
  const t = labels.sessionStats;
  const [refresh, setRefresh] = useState(0);
  const trusted = status.trusted !== false;
  const { answer, reload } = useContextWindow({ labels, sessionId: trusted ? session.id : "", events: status.events, configKey: status.configKey });
  const view = answer && "view" in answer ? answer.view : undefined;
  const value = view && windowOccupancy(view);
  const summary = value == null ? labels.ctxWindowOccupancyUnknown : fill(labels.ctxWindowOccupancy, { percent: percent.format(value) });
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const preview = () => {
    window.clearTimeout(timer.current);
    setMode(mode => mode === "pinned" ? mode : "preview");
  };
  const close = () => setMode("closed");
  return (
    <span ref={anchor} className="popover-anchor context-meter"
      onPointerEnter={event => { if (event.pointerType !== "touch") preview(); }}
      onPointerLeave={() => {
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => {
          if (!anchor.current?.contains(document.activeElement)) setMode(mode => mode === "preview" ? "closed" : mode);
        }, 170);
      }}>
      <button type="button" className="meter-control" aria-label={trusted ? summary : t.title} aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? id : undefined}
        onFocus={event => { if (event.currentTarget.matches(":focus-visible")) preview(); }}
        onClick={() => setMode(mode === "pinned" ? "closed" : "pinned")}>
        <ContextRing value={value} />
      </button>
      <AnchoredPopover open={open} onClose={close} placement="above-end" label={t.title} className="meter-popover">
        <div id={id}>
          <div className="meter-title"><strong>{t.title}</strong><span>LumenCortex</span>
            <button type="button" className="icon-btn is-sm" aria-label={labels.runtimeRefresh} onClick={() => {
              if (trusted) reload();
              setRefresh(n => n + 1);
            }}><Icon name="refresh" size={13} /></button>
          </div>
          <SessionStats session={session} events={status.events} messages={status.messages} step={view?.step} labels={labels} nextEffort={nextEffort} refresh={refresh} />
          {!trusted ? <p role="status">{labels.ctxTrustRequired}</p>
            : answer && "error" in answer ? <RegionErrorBanner error={answer.error} labels={labels} />
            : value != null && view ? <details className="stats-context">
            <summary><span>{t.window}</span><span>{view.used.tokens?.toLocaleString()} / {view.usableLimit.tokens?.toLocaleString()}</span>
              <strong>{percent.format(value)}</strong><Icon name="collapse" size={13} /></summary>
            <div><ContextWindow window={view} labels={labels} /></div>
          </details> : <p role="status">{!answer ? labels.ctxRefreshing : view?.sampleStatus === "no_answer" ? labels.ctxWindowNoAnswer : summary}</p>}
          {view?.sampleRelation === "prior_window" && <p>{labels.ctxWindowPrior}</p>}
          {status.onOpenContext && <button type="button" className="popover-footer-link" onClick={() => { close(); status.onOpenContext?.(); }}>
            {t.more}<Icon name="expand" size={14} />
          </button>}
        </div>
      </AnchoredPopover>
    </span>
  );
}

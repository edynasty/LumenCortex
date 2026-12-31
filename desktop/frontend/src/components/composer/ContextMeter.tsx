import { createContext, useContext, useEffect, useId, useRef, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { Conversation } from "../../app/hooks/useConversation";
import type { AgentEffort, Message, RuntimeEvent, Session } from "../../types";
import { ContextWindow, useContextWindow, windowOccupancy } from "../inspector/SessionAuthoritySections";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { Icon } from "../primitives/Icon";
import { SessionStats } from "./SessionStats";
import "./composer-status.css";

type Status = {
  session?: Session; events: RuntimeEvent[]; messages?: Message[]; configKey: string;
  fast: Conversation["fast"]; onOpenContext?: () => void;
};
export const ComposerStatus = createContext<Status | null>(null);
const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });

function Bucket({ value }: { value?: number }) {
  const id = useId();
  const level = Math.min(1, Math.max(0, value ?? 0)) * 14;
  const shape = "M3 5.5 5 18Q5.3 20 12 20T19 18L21 5.5";
  return <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true" className="context-bucket">
    <defs><clipPath id={id}><path d={shape} /></clipPath></defs>
    {value != null && <g clipPath={`url(#${id})`} fill="var(--accent-fg)">
      <rect x="3" y={20 - level} width="18" height={level} opacity=".72" />
      {level > 0 && <ellipse cx="12" cy={20 - level} rx="9" ry={Math.min(level / 2, 1.6)} />}
    </g>}
    <g fill="none" stroke="currentColor" strokeWidth="1.55">
      <path d={shape} strokeDasharray={value == null ? "2.5 2" : undefined} />
      <ellipse cx="12" cy="5.5" rx="9" ry="2.6" />
    </g>
    {value == null && <text x="12" y="17" textAnchor="middle" fill="currentColor" fontSize="10">?</text>}
  </svg>;
}

type MeterProps = { labels: AppCopy; nextEffort?: AgentEffort | "" };

export function ContextMeter(props: MeterProps) {
  const status = useContext(ComposerStatus);
  return status?.session ? <Meter key={status.session.id} status={status} session={status.session} {...props} /> : null;
}

function Meter({ status, session, labels, nextEffort }: MeterProps & { status: Status; session: Session }) {
  const [mode, setMode] = useState<"closed" | "preview" | "pinned">("closed");
  const open = mode !== "closed";
  const timer = useRef<number | undefined>(undefined);
  const anchor = useRef<HTMLSpanElement>(null);
  const id = useId();
  const t = labels.sessionStats;
  const { answer, reload } = useContextWindow({ labels, sessionId: session.id, events: status.events, configKey: status.configKey });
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
      <button type="button" className="meter-control" aria-label={summary} aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? id : undefined}
        onFocus={event => { if (event.currentTarget.matches(":focus-visible")) preview(); }}
        onClick={() => setMode(mode === "pinned" ? "closed" : "pinned")}>
        <Bucket value={value} />
      </button>
      <AnchoredPopover open={open} onClose={close} placement="above-end" label={t.title} className="meter-popover">
        <div id={id}>
          <div className="meter-title"><strong>{t.title}</strong><span>LumenCortex</span>
            <button type="button" className="icon-btn is-sm" aria-label={labels.runtimeRefresh} disabled={!answer} onClick={reload}><Icon name="refresh" size={13} /></button>
          </div>
          {value != null && view ? <details className="stats-context">
            <summary><span>{t.window}</span><span>{view.used.tokens?.toLocaleString()} / {view.usableLimit.tokens?.toLocaleString()}</span>
              <strong>{percent.format(value)}</strong><Icon name="collapse" size={13} /></summary>
            <div><ContextWindow window={view} labels={labels} /></div>
          </details> : <p role="status">{!answer ? labels.ctxRefreshing : view?.sampleStatus === "no_answer" ? labels.ctxWindowNoAnswer : summary}</p>}
          {view?.sampleRelation === "prior_window" && <p>{labels.ctxWindowPrior}</p>}
          <SessionStats session={session} events={status.events} messages={status.messages} step={view?.step} labels={labels} nextEffort={nextEffort} />
          {status.onOpenContext && <button type="button" className="popover-footer-link" onClick={() => { close(); status.onOpenContext?.(); }}>
            {t.more}<Icon name="expand" size={14} />
          </button>}
        </div>
      </AnchoredPopover>
    </span>
  );
}

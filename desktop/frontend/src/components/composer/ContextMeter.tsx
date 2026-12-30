import { createContext, useContext, useId, useState } from "react";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { Conversation } from "../../app/hooks/useConversation";
import type { RuntimeEvent } from "../../types";
import { ContextWindow, useContextWindow, windowOccupancy } from "../inspector/SessionAuthoritySections";
import { AnchoredPopover } from "../primitives/AnchoredPopover";
import { Icon } from "../primitives/Icon";
import "./composer-status.css";

type Status = { sessionId: string; events: RuntimeEvent[]; configKey: string; fast: Conversation["fast"] };
export const ComposerStatus = createContext<Status | null>(null);
const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });

export function ContextMeter({ labels }: { labels: AppCopy }) {
  const status = useContext(ComposerStatus);
  const [hovered, setHovered] = useState(false);
  const [pinned, setPinned] = useState(false);
  const [focused, setFocused] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  const id = useId();
  const open = pinned || (!dismissed && (hovered || focused));
  const { answer, reload } = useContextWindow({ labels, sessionId: status?.sessionId ?? "", events: status?.events ?? [], configKey: status?.configKey });
  const view = answer && "view" in answer ? answer.view : null;
  const value = view && windowOccupancy(view);
  const summary = value == null ? labels.ctxWindowOccupancyUnknown : fill(labels.ctxWindowOccupancy, { percent: percent.format(value) });
  const close = () => { setPinned(false); setDismissed(true); };
  if (!status?.sessionId) return null;
  return (
    <span className="popover-anchor context-meter"
      onPointerEnter={(event) => { if (event.pointerType !== "touch") { setDismissed(false); setHovered(true); } }}
      onPointerLeave={() => setHovered(false)}
      onFocus={() => { setDismissed(false); setFocused(true); }}
      onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) setFocused(false); }}>
      <button type="button" className="meter-control" aria-label={summary} aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? id : undefined}
        onClick={() => { if (pinned) close(); else { setDismissed(false); setPinned(true); } }}>
        <svg width="18" height="18" viewBox="0 0 20 20" aria-hidden="true">
          <circle className="meter-track" cx="10" cy="10" r="7.5" strokeDasharray={value == null ? "2 2" : undefined} />
          {value != null && <circle className="meter-value" cx="10" cy="10" r="7.5" pathLength="100" strokeDasharray={`${Math.min(100, Math.max(0, value * 100))} 100`} transform="rotate(-90 10 10)" />}
        </svg>
      </button>
      <AnchoredPopover open={open} onClose={close} placement="above-end" label={labels.ctxWindowTitle} className="meter-popover">
        <div id={id}>
          <div className="meter-title"><strong>{labels.ctxWindowTitle}</strong>
            <button type="button" className="icon-btn is-sm" aria-label={labels.runtimeRefresh} disabled={!answer} onClick={reload}><Icon name="refresh" size={13} /></button>
          </div>
          {view ? <ContextWindow window={view} labels={labels} /> : <p role="status">{!answer ? labels.ctxRefreshing : summary}</p>}
        </div>
      </AnchoredPopover>
    </span>
  );
}

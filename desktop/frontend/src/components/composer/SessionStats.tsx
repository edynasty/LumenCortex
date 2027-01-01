import { useEffect, useId, useMemo, useState, type ReactNode } from "react";
import { EFFORT_LABEL_KEY } from "../../app/model-selection";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { shortCount } from "../../lib/thread-signals";
import type { AgentEffort, Message, RuntimeEvent, Session } from "../../types";
import { Icon } from "../primitives/Icon";
import { userTurns, type RecentReceipts } from "./session-stats";
import { useSessionReceipts } from "./useSessionReceipts";

const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });
const rate = (value: number) => `${value.toFixed(1)} tok/s`;
type Labels = AppCopy["sessionStats"];

function CacheAge({ at, t }: { at: string; t: Labels }) {
  const [now, setNow] = useState(Date.now);
  const age = Math.floor((now - Date.parse(at)) / 1000);
  const interval = age < 60 ? 1000 : 30_000;
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), interval);
    return () => window.clearInterval(timer);
  }, [interval]);
  if (!Number.isFinite(age) || age < 0) return null;
  const elapsed = age < 60 ? fill(t.seconds, { n: age }) : age < 3600 ? fill(t.minutes, { n: Math.floor(age / 60) })
    : age < 86400 ? fill(t.hours, { n: Math.floor(age / 3600) }) : fill(t.days, { n: Math.floor(age / 86400) });
  return <Row label={t.state}>
    <span title={fill(t.age, { age: elapsed })}><small>{elapsed}</small> <span className={`stats-badge ${age < 180 ? "is-hot" : age < 300 ? "is-warm" : ""}`}>
      {age < 180 ? t.hot : age < 300 ? t.warm : t.cold}
    </span></span>
  </Row>;
}

// Horizontal tangents keep the curve between measured values. Close each filled run
// independently so that a missing bucket leaves a real gap in both line and area.
function series(values: (number | undefined)[], ceiling: number) {
  let stroke = "", area = "", section = "";
  const points = values.map((value, i) => {
    if (value == null) return;
    const dx = 264 / Math.max(values.length - 1, 1);
    const x = values.length === 1 ? 140 : 8 + dx * i;
    const y = 71 - value / (ceiling || 1) * 63;
    const prev = values[i - 1];
    const mid = x - dx / 2;
    if (prev == null) section = `M${x} 71L${x} ${y}`;
    const segment = prev == null ? `M${x} ${y}` : `C${mid} ${71 - prev / (ceiling || 1) * 63} ${mid} ${y} ${x} ${y}`;
    stroke += segment;
    if (prev != null) section += segment;
    if (values[i + 1] == null) area += `${section}L${x} 71Z`;
    return { x, y, isolated: prev == null && values[i + 1] == null };
  });
  return { stroke, area, points };
}

function Recent({ stats: { samples, peak }, t }: { stats: RecentReceipts; t: Labels }) {
  const id = useId();
  const [selected, setSelected] = useState<number>();
  const speeds = samples.map(point => point.speed);
  const hits = samples.map(point => point.hit);
  const measured = speeds.filter((value): value is number => value != null);
  const mean = measured.length ? measured.reduce((sum, value) => sum + value, 0) / measured.length : undefined;
  const speed = series(speeds, peak ?? 1);
  const cache = series(hits, 1);
  const index = Math.min(selected ?? samples.length - 1, samples.length - 1);
  const point = samples[index];
  if (!point || (mean == null && !hits.some(v => v != null))) return null;
  const y = 71 - (mean ?? 0) / (peak || 1) * 63;
  const active = `${fill(t.sample, { n: point.ordinal })} · ${point.speed == null ? "—" : rate(point.speed)} · ${point.hit == null ? "—" : percent.format(point.hit)}`;
  return <section className="stats-trend">
    <div><strong>{t.trend}</strong><span>{fill(t.recent, { count: samples.length })}{mean != null && ` ${t.mean} ${rate(mean)}`}</span></div>
    <div className="stats-plot" title={t.rateHint}>
      <svg viewBox="0 0 280 78" preserveAspectRatio="none" role="img"
        aria-label={`${t.speed}: ${speeds.map(v => v == null ? "—" : rate(v)).join(", ")}. ${t.cache}: ${hits.map(v => v == null ? "—" : percent.format(v)).join(", ")}`}>
        <defs><linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="var(--c1)" stopOpacity=".34" /><stop offset="1" stopColor="var(--c1)" stopOpacity=".015" />
        </linearGradient></defs>
        <path d={speed.area} fill={`url(#${id})`} />
        {mean != null && <path d={`M8 ${y}H272`} stroke="var(--fg-3)" opacity=".65" strokeDasharray="4 4" />}
        {[speed, cache].map((line, i) => <g key={i} className={i ? "stats-cache" : "stats-speed"}>
          <path d={line.stroke} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
          {line.points.map((p, n) => p && (p.isolated || n === index) && <g key={n} fill="currentColor">
            {n === index && <circle cx={p.x} cy={p.y} r="6" opacity=".24" />}
            <circle cx={p.x} cy={p.y} r={n === index ? 3 : 2} />
          </g>)}
        </g>)}
      </svg>
      {samples.length > 1 && <input type="range" min={0} max={samples.length - 1} value={index} aria-label={t.trend} aria-valuetext={active}
        onChange={event => setSelected(event.currentTarget.valueAsNumber)} onBlur={() => setSelected(undefined)}
        onPointerMove={event => {
          const box = event.currentTarget.getBoundingClientRect();
          const fraction = ((event.clientX - box.left) / box.width * 280 - 8) / 264;
          setSelected(Math.round(Math.min(1, Math.max(0, fraction)) * (samples.length - 1)));
        }} onPointerLeave={() => setSelected(undefined)} />}
    </div>
    <div className="stats-legend"><span><i className="stats-speed" />{t.speed} (tok/s)</span><span><i className="stats-cache" />{t.cache} (%)</span></div>
    <div className="stats-point"><span>{active}</span><small className="stats-badge" title={t.packetHint}>{t.packet}</small></div>
  </section>;
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return <div><dt>{label}</dt><dd>{children}</dd></div>;
}

export function SessionStats({ session, events, messages, step, labels, nextEffort, refresh }: {
  nextEffort?: AgentEffort | ""; refresh: number;
  session: Session; events: readonly RuntimeEvent[]; messages?: readonly Message[]; step?: string; labels: AppCopy;
}) {
  const t = labels.sessionStats;
  const usage = session.usage;
  const { totals, recent, failed, loading } = useSessionReceipts(session.id, events, usage?.requests, refresh);
  const turns = useMemo(() => messages && userTurns(messages, session.id), [messages, session.id]);
  const last = recent.samples.at(-1);
  const model = recent.model ?? session.modelRef ?? session.model;
  const steps = Math.max(usage?.requests ?? 0, last?.ordinal ?? 0, last?.step ?? 0, Number(step) || 0) || undefined;
  const partial = usage?.requests != null && ((usage.completeInputs ?? 0) < usage.requests || (usage.completeOutputs ?? 0) < usage.requests)
    && (usage.reportedTotals ?? 0) < usage.requests;
  const average = totals?.average ?? recent.average;
  const peak = totals?.peak ?? recent.peak;
  const requests = Math.max(usage?.requests ?? 0, last?.ordinal ?? 0);
  const thinking = totals?.thought != null && totals.output ? totals.thought / totals.output : undefined;
  const fresh = totals?.cached != null && totals.input != null ? totals.input - totals.cached : undefined;
  // Total tokens can include a provider discrepancy. Never replace it with input + output,
  // or use a preceding session row as the denominator of a newer receipt.
  const currentRow = requests === (usage?.requests ?? 0);
  const total = currentRow ? usage?.totalTokens ?? totals?.total : totals?.total;
  return <>
    <dl className="stats-rows">
      {(turns != null || steps != null) && <Row label={[turns != null && t.turns, steps != null && t.step].filter(Boolean).join(" / ")}>
        {[turns, steps].filter(n => n != null).join(" / ")}
      </Row>}
      {model && <Row label={recent.model ? t.model : t.recorded}><code title={model}>{model}</code></Row>}
      {nextEffort != null && <Row label={t.nextEffort}>
        {thinking != null && <small>{t.thinking} {percent.format(thinking)} </small>}
        <span className="stats-badge is-hot">{nextEffort ? labels[EFFORT_LABEL_KEY[nextEffort]] : labels.effortDefault}</span>
      </Row>}
      {total != null && <Row label={t.total}>{currentRow && partial && <small>{t.partial} </small>}<span title={total.toLocaleString()}>{shortCount(total)}</span></Row>}
      {totals?.cost != null && <Row label={t.cost}>${totals.cost.toFixed(2)}</Row>}
      {recent.at && last?.hit != null && <CacheAge at={recent.at} t={t} />}
      {average != null && <Row label={t.avg}>{!totals?.completeRates && <small>{t.partial} </small>}{rate(average)}</Row>}
      {peak != null && <Row label={t.peak}>{!totals?.completeRates && <small>{t.partial} </small>}{rate(peak)}</Row>}
      {last?.speed != null && <Row label={t.latest}>{rate(last.speed)}</Row>}
    </dl>
    {!usage && !last && !loading && <p>{t.noUsage}</p>}
    {failed && <p role="status">{t.historyFailed}</p>}
    <Recent stats={recent} t={t} />
    {totals?.hit != null && <dl className="stats-rows"><Row label={t.hit}>
      <span className="stats-hit"><meter min={0} max={1} value={totals.hit} aria-label={t.hit} />{percent.format(totals.hit)}</span>
    </Row></dl>}
    {(usage || last) && <details className="stats-more">
      <summary>{t.details}<Icon name="collapse" size={13} /></summary>
      <dl className="stats-rows">
        {([[t.input, fresh], [t.cached, totals?.cached], [t.output, totals?.output ?? (currentRow ? usage?.completionTokens : undefined)], [t.reasoning, totals?.thought]] as const)
          .map(([label, value]) => value != null && <Row key={label} label={label}>
            {total != null && total > 0 && !(currentRow && partial) && <small>{percent.format(value / total)} </small>}{value.toLocaleString()}
          </Row>)}
        {requests > 0 && <Row label={t.requests}>{requests.toLocaleString()}</Row>}
        {totals && <Row label={`${t.tools} / ${t.retries}`}>{!totals.covered && <small>{t.partial} </small>}{totals.tools} / {totals.retries}</Row>}
        {totals?.modelMs != null && <Row label={t.modelTime}>{(totals.modelMs / 1000).toFixed(1)} s</Row>}
        {totals?.toolMs != null && <Row label={t.toolTime}>{(totals.toolMs / 1000).toFixed(1)} s</Row>}
        {recent.at && <Row label={t.observed}><time dateTime={recent.at}>{new Date(recent.at).toLocaleString()}</time></Row>}
      </dl>
    </details>}
  </>;
}

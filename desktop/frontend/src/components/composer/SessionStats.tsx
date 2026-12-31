import { useMemo, type ReactNode } from "react";
import { EFFORT_LABEL_KEY } from "../../app/model-selection";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import { shortCount } from "../../lib/thread-signals";
import type { AgentEffort, Message, RuntimeEvent, Session } from "../../types";
import { recentStats, userTurns } from "./session-stats";

const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });
const rate = (value: number) => `${value.toFixed(1)} tok/s`;
type Labels = AppCopy["sessionStats"];

// Separate 0-based scales: combining a variable token rate and a percentage on
// one axis would imply equivalence. Missing samples deliberately break the line.
function Sparkline({ values, ceiling, label, format }: {
  values: (number | undefined)[]; ceiling: number; label: string; format: (n: number) => string;
}) {
  if (values.length < 2) return null;
  let path = "";
  const points = values.map((value, i) => {
    if (value == null) return null;
    const x = 3 + 234 * i / (values.length - 1);
    const y = 30 - 26 * value / (ceiling || 1);
    path += `${values[i - 1] == null ? "M" : "L"}${x} ${y}`;
    return <circle key={i} cx={x} cy={y} r={i === values.length - 1 ? 2.6 : 1.6} fill="currentColor" />;
  });
  return <svg viewBox="0 0 240 34" preserveAspectRatio="none" role="img"
    aria-label={`${label}: ${values.map(v => v == null ? "—" : format(v)).join(", ")}`}>
    <path d="M3 30H237" stroke="var(--line-strong)" />
    <path d={path} fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round" />
    {points}
  </svg>;
}

function Recent({ stats, t }: { stats: ReturnType<typeof recentStats>; t: Labels }) {
  const { samples, peak, average } = stats;
  const last = samples.at(-1);
  const hits = samples.some(point => point.hit != null);
  if (!last || (average == null && !hits)) return null;
  return <section className="stats-trend" title={t.rateHint}>
    <div><strong>{t.trend}</strong><span>{fill(t.recent, { count: samples.length })}</span></div>
    {average != null && peak != null && <>
      <div className="stats-speed"><span>{t.speed}</span><b>{t.latest} {last.speed == null ? t.unavailable : rate(last.speed)}</b></div>
      <Sparkline values={samples.map(point => point.speed)} ceiling={peak} label={t.speed} format={rate} />
      <div><span>{t.avg} {rate(average)}</span><span>{t.peak} {rate(peak)}</span></div>
    </>}
    {hits && <>
      <div className="stats-cache"><span>{t.cache}</span><b>{t.latest} {last.hit == null ? t.unavailable : percent.format(last.hit)}</b></div>
      <Sparkline values={samples.map(point => point.hit)} ceiling={1} label={t.cache} format={percent.format} />
    </>}
  </section>;
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return <div><dt>{label}</dt><dd>{children}</dd></div>;
}

export function SessionStats({ session, events, messages, step, labels, nextEffort }: {
  nextEffort?: AgentEffort | "";
  session: Session; events: readonly RuntimeEvent[]; messages?: readonly Message[]; step?: string; labels: AppCopy;
}) {
  const t = labels.sessionStats;
  const requests = session.usage?.requests;
  const stats = useMemo(() => recentStats(events, session.id, requests), [events, session.id, requests]);
  const turns = useMemo(() => messages && userTurns(messages, session.id), [messages, session.id]);
  const last = stats.samples.at(-1);
  const usage = session.usage;
  const model = stats.model ?? session.modelRef ?? session.model;
  const partial = usage?.requests != null && ((usage.completeInputs ?? 0) < usage.requests || (usage.completeOutputs ?? 0) < usage.requests)
    && (usage.reportedTotals ?? 0) < usage.requests;
  return <>
    <dl className="stats-rows">
      {model && <Row label={stats.model ? t.model : t.recorded}><code title={model}>{model}</code></Row>}
      {nextEffort != null && <Row label={t.nextEffort}>{nextEffort ? labels[EFFORT_LABEL_KEY[nextEffort]] : labels.effortDefault}</Row>}
      {last?.reasoning != null && <Row label={t.thinking}>{percent.format(last.reasoning)}</Row>}
      {(turns != null || step) && <Row label={[turns != null && t.turns, step && t.step].filter(Boolean).join(" / ")}>
        {[turns, step].filter(n => n != null).join(" / ")}
      </Row>}
      {usage?.requests != null && <Row label={t.requests}>{usage.requests.toLocaleString()}</Row>}
      {usage?.totalTokens != null && <Row label={t.total}>{partial && <small>{t.partial} </small>}
        <span title={usage.totalTokens.toLocaleString()}>{shortCount(usage.totalTokens)}</span>
      </Row>}
      {(usage?.promptTokens != null || usage?.completionTokens != null) && <Row label={t.inputOutput}>
        {usage.promptTokens == null ? "—" : shortCount(usage.promptTokens)} / {usage.completionTokens == null ? "—" : shortCount(usage.completionTokens)}
      </Row>}
      {stats.at && <Row label={t.observed}><time dateTime={stats.at}>{new Date(stats.at).toLocaleTimeString()}</time></Row>}
      {last?.output != null && <Row label={t.output}>{last.output.toLocaleString()} tokens</Row>}
      {last?.ms != null && <Row label={t.duration}>{last.ms.toLocaleString()} ms</Row>}
    </dl>
    {!usage && !last && <p>{t.noUsage}</p>}
    <Recent stats={stats} t={t} />
  </>;
}

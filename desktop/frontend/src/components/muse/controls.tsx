import { useState, type ReactNode } from "react";
import { useMuse, type Action } from "../../app/hooks/useMuse";
import type { CampaignLimits, GoalAcceptance, MuseAPI } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { museCopy as t } from "./copy";

export function Result({ query, empty }: { query: { loading: boolean; error?: string }; empty?: boolean }) {
  if (query.error) return <p role="alert" className="muse-error">{query.error}</p>;
  if (query.loading || empty) return <p role="status" className="muse-note">{query.loading ? t.loading : t.empty}</p>;
  return null;
}

export function ActionButton<K extends Action>({ op, body, children, confirm, primary, danger, disabled, done, committed }: {
  op: K; body: MuseAPI[K][0]; children: ReactNode; confirm?: string; primary?: boolean; danger?: boolean; disabled?: boolean;
  done?: (data: MuseAPI[K][1]) => void;
  committed?: () => void; // Also runs when only the original receipt confirms success.
}) {
  const m = useMuse();
  const missing = m.missing(op);
  return <Button size="sm" variant={danger ? "danger" : primary ? "primary" : "secondary"} title={missing ? t.missing + missing : undefined}
    disabled={disabled || m.busy || (!!m.pending && op !== "DispatchAnswerPermission") || !!missing}
    onClick={async () => {
      if (confirm && !window.confirm(confirm)) return;
      const result = await m.act(op, body, committed);
      if (result) { committed?.(); done?.(result); }
    }}>{children}</Button>;
}

export function Field({ title, children }: { title: string; children: ReactNode }) {
  return <label className="muse-field"><span>{title}</span>{children}</label>;
}

export function Facts({ rows }: { rows: [string, ReactNode][] }) {
  return <dl className="muse-facts">{rows.map(([name, value]) => value !== undefined && value !== null && value !== "" && (
    <div key={name}><dt>{name}</dt><dd>{typeof value === "boolean" ? (value ? t.yes : t.no) : value}</dd></div>
  ))}</dl>;
}

export function Pages<T extends string | number>({ after, next, move }: { after: T; next?: T; move: (cursor: T) => void }) {
  if (!after && !next) return null;
  return <div className="muse-actions">
    {!!after && <Button size="sm" onClick={() => move((typeof after === "number" ? 0 : "") as T)}>{t.first}</Button>}
    {!!next && <Button size="sm" onClick={() => move(next)}>{t.next}</Button>}
  </div>;
}

export function Deadline({ ms }: { ms?: number }) {
  const [value] = useState(() => {
    const d = new Date(ms ?? Date.now() + 60 * 60 * 1000);
    return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 23);
  });
  return <Field title={t.deadline}><input type="datetime-local" name="deadline" required step="0.001" defaultValue={value} /></Field>;
}

export function LimitFields({ limits }: { limits?: CampaignLimits }) {
  return <div className="muse-grid">
    <Field title={t.attempts}><input type="number" min={1} max={10000} name="attempts" defaultValue={limits?.maxAttempts ?? 3} required /></Field>
    <Field title={t.requests}><input type="number" min={1} max={1000000} name="requests" defaultValue={limits?.maxRequests ?? 8} required /></Field>
    <Field title={t.tools}><input type="number" min={0} max={1000000} name="tools" defaultValue={limits?.maxTools ?? 4} required /></Field>
    <Field title={t.wall}><input type="number" min={1} name="wall" defaultValue={limits?.maxActiveMs ?? 300000} required /></Field>
    <Deadline ms={limits?.deadlineMs} />
  </div>;
}

export function limitsFrom(data: FormData): CampaignLimits {
  return { maxAttempts: Number(data.get("attempts")), maxRequests: Number(data.get("requests")), maxTools: Number(data.get("tools")),
    maxActiveMs: Number(data.get("wall")), deadlineMs: Date.parse(String(data.get("deadline"))) };
}

export function Contract({ acceptance, limits }: { acceptance: GoalAcceptance; limits: CampaignLimits }) {
  return <Facts rows={[[t.required, acceptance.requiredKeys?.join(", ")], [t.final, acceptance.finalSha256], [t.verify, !!acceptance.verification], [t.delivery, !!acceptance.delivery],
    [t.attempts, limits.maxAttempts], [t.requests, limits.maxRequests], [t.tools, limits.maxTools], [t.wall, limits.maxActiveMs], [t.deadline, new Date(limits.deadlineMs).toLocaleString()]]} />;
}

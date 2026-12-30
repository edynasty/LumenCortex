import { useState } from "react";
import type { RoutineQuota, RoutineView } from "../../lib/muse-types";
import { useMuseQuery } from "../../app/hooks/useMuse";
import { Button } from "../primitives/Button";
import { ActionButton, Contract, Facts, Pages, Result } from "./controls";
import { museCopy as t } from "./copy";

export function SentinelInbox({ botId, initialCardId }: { botId: string; initialCardId?: string }) {
  const [after, move] = useState("");
  const [cardId, focus] = useState(initialCardId);
  const page = useMuseQuery("CardList", cardId ? null : { botId, after, limit: 12 }, 5000);
  const target = useMuseQuery("CardGet", cardId ? { botId, cardId } : null, 5000);
  const cards = cardId ? (target.data ? [target.data] : []) : page.data?.cards;
  return <>
    <div><h2>{t.cards}</h2><p className="muse-note">{t.decisionHint}</p></div>
    {cardId && <Button size="sm" onClick={() => focus(undefined)}>{t.backToList}</Button>}
    <Result query={cardId ? target : page} empty={!cards?.length} />
    {cards?.map(c => {
      const spec = c.spec;
      const ref = { botId, cardId: c.id, expectedRevision: c.revision, expectedDecisionDigest: c.digest };
      const expired = c.state === "pending" && Date.now() >= c.expiresMs;
      const options = spec.kind === "confirm" ? [{ id: "confirm", label: spec.confirmLabel || t.confirm, actionRef: spec.actionRef }, { id: "reject", label: spec.cancelLabel || t.reject, actionRef: undefined }] : spec.options;
      return <article className="muse-section" key={c.id}>
        <div className="muse-actions"><h2>{spec.title}</h2><span className="muse-state">{expired ? t.expired : t.state(c.state)}</span></div>
        {spec.message && <p>{spec.message}</p>}
        <Facts rows={[[t.goal, c.goalId], [t.turnId, c.turnId], [t.workspace, c.bindingId], [t.until, new Date(c.expiresMs).toLocaleString()], [t.action, spec.actionRef], [t.decision, c.choiceId], [t.continuation, c.continuationState], [t.result, c.continuationTurnId]]} />
        {c.state === "pending" && !expired && <div className="muse-actions">
          {options.map(o => <ActionButton key={o.id} op="CardAnswer" body={{ ...ref, choiceId: o.id }} primary={o.id === "confirm"}>{o.label}{o.actionRef && spec.kind === "choice" ? ` · ${o.actionRef}` : ""}</ActionButton>)}
          <ActionButton op="CardCancel" body={ref} confirm={t.cancelling}>{t.cancel}</ActionButton>
        </div>}
      </article>;
    })}
    <Pages after={after} next={page.data?.next} move={move} />
  </>;
}

export function RoutinePanel({ botId, initialRoutineId }: { botId: string; initialRoutineId?: string }) {
  const [proposals, set] = useState(true);
  const [after, move] = useState("");
  const [routineId, focus] = useState(initialRoutineId);
  const target = useMuseQuery("RoutineGet", routineId ? { botId, routineId } : null, 10000);
  const list = useMuseQuery(proposals ? "RoutineProposals" : "RoutineList", routineId ? null : { botId, after, limit: 12 }, 10000);
  if (routineId) return <>
    <Button size="sm" onClick={() => { set(target.data?.state === "proposed"); focus(undefined); }}>{t.backToList}</Button>
    <Result query={target} />
    {target.data && <Routine r={target.data} approved={() => { set(false); focus(undefined); }} />}
  </>;
  return <>
    <div className="muse-actions">{[true, false].map(v => <Button key={String(v)} aria-pressed={v === proposals} onClick={() => { move(""); set(v); }}>{v ? t.proposals : t.routines}</Button>)}</div>
    <p className="muse-note">{t.approveHint}</p>
    <Result query={list} empty={!list.data?.routines.length} />
    {list.data?.routines.map(r => <Routine key={r.id} r={r} approved={() => { set(false); move(""); }} />)}
    <Pages after={after} next={list.data?.next} move={move} />
  </>;
}

function Quota({ title, q }: { title: string; q: RoutineQuota }) {
  return <div><strong>{title}</strong><Facts rows={[[t.attempts, q.maxAttempts], [t.requests, q.maxRequests], [t.tools, q.maxTools], [t.wall, q.maxActiveMs]]} /></div>;
}

function Routine({ r, approved }: { r: RoutineView; approved: () => void }) {
  const [after, move] = useState(0);
  const [history, open] = useState(false);
  const ref = { botId: r.botId, routineId: r.id };
  const control = { ...ref, expectedRevision: r.revision, expectedDigest: r.digest };
  const runs = useMuseQuery("RoutineHistory", history && r.goalId ? { ...ref, after, limit: 10 } : null);
  const work = useMuseQuery("DispatchWorkOrder", history && r.goalId ? { botId: r.botId, goalId: r.goalId, limit: 20 } : null);
  const executions = useMuseQuery("DispatchList", history && r.goalId ? { botId: r.botId, limit: 50 } : null);
  const { trigger, window: quota, episodeLimits } = r.spec;
  return <article className="muse-section">
    <div className="muse-actions"><h2>{r.spec.title}</h2><span className="muse-state">{t.state(r.state)}</span></div>
    <p>{r.spec.objective}</p>
    <Facts rows={[[t.reason, r.reason], [t.mode, t.state(r.spec.mode)], [t.scope, r.bindingId || t.noBinding], [t.trigger, [trigger.kind, trigger.at, trigger.timezone].filter(Boolean).join(" · ")],
      [t.source, trigger.source], [t.event, trigger.eventType], [t.interval, trigger.intervalSeconds], [t.discovery, r.spec.discovery], [t.perScan, r.spec.maxItemsPerScan],
      [t.tools, r.spec.requestedTools?.join(", ") || "—"], [t.goal, r.goalId], [t.grant, r.grantId], [t.revision, r.revision], [t.digest, r.digest]]} />
    <Contract limits={r.spec.limits} acceptance={r.spec.acceptance} />
    {quota && <Quota title={`${t.window} · ${quota.period} × ${quota.maxEpisodes}`} q={quota.limits} />}
    {episodeLimits && <Quota title={t.quota} q={episodeLimits} />}
    <div className="muse-actions">
      {r.state === "proposed" && <><ActionButton op="RoutineApprove" body={control} confirm={t.approveHint} done={approved} primary>{t.approve}</ActionButton><ActionButton op="RoutineReject" body={control}>{t.reject}</ActionButton></>}
      {["approved_disabled", "paused", "disabled"].includes(r.state) && <ActionButton op="RoutineEnable" body={control} primary confirm={t.approvalWarning}>{t.enable}</ActionButton>}
      {r.state === "enabled" && <ActionButton op="RoutinePause" body={control}>{t.pause}</ActionButton>}
      {["enabled", "paused"].includes(r.state) && <ActionButton op="RoutineDisable" body={control}>{t.disable}</ActionButton>}
      {r.grantId && !["expired", "revoked"].includes(r.state) && <ActionButton op="RoutineRevoke" body={control} confirm={t.revokeHint}>{t.revoke}</ActionButton>}
      {r.goalId && <Button size="sm" aria-expanded={history} onClick={() => open(!history)}>{t.history}</Button>}
    </div>
    {history && <><Result query={runs} empty={!runs.data?.attempts.length} />{runs.data?.attempts.map(a => <p key={a.attemptId}>{a.episodeId} · {t.state(a.state)} · {a.decision} {a.reason}</p>)}
      <Pages after={after} next={runs.data?.next} move={move} />
      <h2>{t.dispatches}</h2><Result query={work} /><Result query={executions} />
      {executions.data?.items.filter(j => j.goalId === r.goalId).sort((a, b) => b.startedMs - a.startedMs).map(j =>
        <p key={j.dispatchId}>{j.dispatchId} · {j.orderId} · {j.harness} · {t.state(j.state)}</p>)}
      {work.data?.orders.filter(o => o.state === "template").map(o => <p key={o.orderId}>{o.orderId} · {t.state(o.state)} · {o.digest}</p>)}
    </>}
  </article>;
}

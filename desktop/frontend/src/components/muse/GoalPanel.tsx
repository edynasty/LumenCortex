import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { GoalView } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Field, LimitFields, limitsFrom, Pages, Result } from "./controls";
import { museCopy as t } from "./copy";

export function GoalPanel({ botId }: { botId: string }) {
  const [after, move] = useState("");
  const [chosen, select] = useState("");
  const [creating, create] = useState(false);
  const list = useMuseQuery("GoalList", { botId, after, limit: 20 }, 8000);
  const id = chosen || list.data?.goals[0]?.goalId;
  const goal = useMuseQuery("GoalGet", id && !creating ? { botId, goalId: id } : null, 6000);
  const m = useMuse();
  return <>
    <div className="muse-actions">
      {!!list.data?.goals.length && <select aria-label={t.goal} value={id} onChange={e => { select(e.target.value); create(false); }}>
        {id && !list.data.goals.some(g => g.goalId === id) && <option value={id}>{id}</option>}
        {list.data.goals.map(g => <option key={g.goalId} value={g.goalId}>{t.state(g.state)} · {g.goalId}</option>)}
      </select>}
      <Pages after={after} next={list.data?.next} move={cursor => { move(cursor); select(""); create(false); }} />
      <Button disabled={!!m.missing("GoalCreate")} onClick={() => create(!creating)}>{creating ? t.close : t.createGoal}</Button>
    </div>
    <Result query={list} empty={!creating && !id} />
    {creating ? <GoalForm botId={botId} done={value => { select(value); create(false); }} /> : <>
      <Result query={goal} />{goal.data && <GoalDetail key={goal.data.goalId} goal={goal.data} />}
    </>}
  </>;
}

function GoalForm({ botId, done }: { botId: string; done: (id: string) => void }) {
  const m = useMuse();
  const [mode, setMode] = useState("continuous");
  const bindings = useMuseQuery("BotBindingList", { botId });
  return <form className="muse-section" onSubmit={async e => {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    const keys = String(data.get("keys")).split(/[,，]/).map(s => s.trim()).filter(Boolean);
    const result = await m.act("GoalCreate", { botId, mode, objective: String(data.get("objective")), bindingId: String(data.get("binding")) || undefined,
      source: mode === "watch" ? String(data.get("source")) : undefined, eventType: mode === "watch" ? String(data.get("event")) : undefined,
      acceptance: { requiredKeys: keys, finalSha256: String(data.get("hash")).trim() || undefined, verification: data.has("verify"), delivery: data.has("delivery") }, limits: limitsFrom(data) });
    if (result) done(result.goalId);
  }}>
    <h2>{t.createGoal}</h2>
    <div className="muse-grid">
      <Field title={t.mode}><select value={mode} onChange={e => setMode(e.target.value)}><option value="continuous">{t.state("continuous")}</option><option value="watch">{t.state("watch")}</option></select></Field>
      <Field title={t.workspace}><select name="binding"><option value="">{t.noBinding}</option>
        {bindings.data?.bindings.filter(b => b.state === "active").map(b => <option key={b.bindingId} value={b.bindingId}>{b.workspaceId}</option>)}
      </select></Field>
      {mode === "watch" && <><Field title={t.source}><input name="source" required /></Field><Field title={t.event}><input name="event" required /></Field></>}
    </div>
    <Field title={t.objective}><textarea name="objective" rows={3} required /></Field>
    <Field title={t.required}><input name="keys" defaultValue="result" /></Field>
    <Field title={t.final}><input name="hash" pattern="sha256:[a-f0-9]{64}" /></Field>
    <div className="muse-actions"><label><input name="verify" type="checkbox" /> {t.verify}</label><label><input name="delivery" type="checkbox" /> {t.delivery}</label></div>
    <LimitFields /><Button type="submit" variant="primary" disabled={m.busy || !!m.pending}>{t.createGoal}</Button>
  </form>;
}

function GoalDetail({ goal: g }: { goal: GoalView }) {
  const m = useMuse();
  const [after, move] = useState(0);
  const ref = { botId: g.botId, goalId: g.goalId };
  const control = { ...ref, revision: g.revision };
  const decisions = useMuseQuery("GoalDecisions", { ...ref, after, limit: 15 });
  const effects = useMuseQuery("GoalEffects", g.state === "blocked" ? ref : null);
  const dispatches = useMuseQuery("DispatchList", g.state === "waiting_dispatch" ? { botId: g.botId, limit: 50 } : null, 6000);
  const cards = useMuseQuery("CardList", g.state === "awaiting_card" ? { botId: g.botId, limit: 50 } : null, 6000);
  const waiting = dispatches.data?.items.find(j => j.goalId === g.goalId && !j.resultId && j.state !== "cancelled");
  const card = cards.data?.cards.find(c => c.goalId === g.goalId && c.state === "pending");
  const terminal = ["completed", "cancelled", "failed"].includes(g.state);
  const b = g.budget;
  const rows: [string, number, number, number, number][] = [
    [t.requests, b.requests, b.reservedRequests, b.unknownRequests, b.limits.maxRequests],
    [t.tools, b.tools, b.reservedTools, 0, b.limits.maxTools],
    [t.wall, b.activeMs, b.reservedMs, b.unknownMs, b.limits.maxActiveMs],
  ];
  return <>
    <section className="muse-section">
      <div className="muse-actions"><h2>{t.state(g.mode)}</h2><span className="muse-state">{t.state(g.state)}</span></div>
      <p>{g.objective}</p>
      <Facts rows={[[t.session, g.controlSessionId], [t.state("continuous"), g.enabled], [t.dispatchRef, waiting?.dispatchId], [t.cardRef, card?.id]]} />
      <Result query={dispatches} /><Result query={cards} />
      <Facts rows={[[t.reason, g.reason], [t.revision, g.revision], [t.workspace, g.bindingId], [t.source, g.source], [t.event, g.eventType], [t.attempt, g.activeAttempt], [t.result, g.final],
        [t.required, g.acceptance.requiredKeys?.join(", ")], [t.final, g.acceptance.finalSha256], [t.verify, !!g.acceptance.verification], [t.delivery, !!g.acceptance.delivery], [t.digest, g.specDigest]]} />
      {!terminal && <div className="muse-actions">
        {g.state === "draft" && <ActionButton primary op="GoalAuthorize" body={control} disabled={!g.enabled} confirm={t.approvalWarning}>{t.authorize}</ActionButton>}
        {g.state === "paused" && <ActionButton op="GoalResume" body={control} disabled={!g.enabled} confirm={t.approvalWarning}>{t.resume}</ActionButton>}
        {["ready", "running", "waiting_event", "waiting_dispatch"].includes(g.state) && <ActionButton op="GoalPause" body={control}>{t.pause}</ActionButton>}
        {g.state !== "awaiting_card" && <ActionButton op="SessionContinuousSet" body={{ ...control, enabled: !g.enabled }}>{g.enabled ? t.disableContinuous : t.enableContinuous}</ActionButton>}
        <ActionButton op="GoalCancel" body={control} confirm={t.cancelling}>{t.cancel}</ActionButton>
      </div>}
    </section>
    <section className="muse-section">
      <h2>{t.budget}</h2><Facts rows={[[t.attempts, `${b.attempts} / ${b.limits.maxAttempts}`], [t.deadline, new Date(b.limits.deadlineMs).toLocaleString()]]} />
      <div className="muse-table"><table><thead><tr>{[t.budget, t.spent, t.held, t.frozen, t.limit, t.remaining].map(title => <th key={title}>{title}</th>)}</tr></thead>
        <tbody>{rows.map(([title, used, held, frozen, limit]) => <tr key={title}><th>{title}</th><td>{used}</td><td>{held}</td><td>{g.reason === "budget_unknown" && title === t.tools ? t.unknown : frozen}</td><td>{limit}</td>
          <td>{g.reason === "budget_unknown" ? t.unknown : Math.max(0, limit - used - held - frozen)}</td></tr>)}</tbody></table></div>
      {g.reason === "budget_unknown" && <p>{t.allowance}</p>}
      {!terminal && <details><summary>{t.increase}</summary><form className="muse-stack" key={g.revision} onSubmit={e => {
        e.preventDefault(); const limits = limitsFrom(new FormData(e.currentTarget));
        if (window.confirm(t.approvalWarning)) void m.act("GoalBudgetUpdate", { ...control, limits });
      }}><LimitFields limits={b.limits} /><Button type="submit" disabled={m.busy || !!m.pending || !!m.missing("GoalBudgetUpdate")}>{t.increase}</Button></form></details>}
    </section>
    <section className="muse-section"><h2>{t.decisions}</h2><Result query={decisions} empty={!decisions.data?.attempts.length} />
      {decisions.data?.attempts.map(a => <div className="muse-row" key={a.attemptId}><div><strong>#{a.ordinal} · {t.state(a.state)}</strong><p>{a.attemptId} · {a.runId}</p></div><span>{t.state(a.decision)} {a.reason}</span></div>)}
      <Pages after={after} next={decisions.data?.next} move={move} />
    </section>
    {g.state === "blocked" && <section className="muse-section"><h2>{t.effects}</h2>
      <ActionButton op="GoalEffectInspect" body={control}>{t.inspect}</ActionButton><Result query={effects} />
      {effects.data?.effects.map(e => <div className="muse-stack" key={e.executionId}>
        <p>{e.executionId} · {t.state(e.outcome)} · {e.disposition} {e.resolution}</p>
        {e.outcome === "outcome_unknown" && !e.resolution && <div className="muse-actions">{(["applied", "not_applied", "abandon"] as const).map(resolution =>
          <ActionButton key={resolution} op="GoalEffectResolve" body={{ ...control, attemptId: e.attemptId, executionId: e.executionId, resolution }} confirm={t.effectWarning}>{resolution === "not_applied" ? t.notApplied : t[resolution]}</ActionButton>)}</div>}
      </div>)}
    </section>}
  </>;
}

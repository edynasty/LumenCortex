import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { CardListView, CardView, DispatchListView, DispatchView, GoalResult, GoalView } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Contract, Facts, LimitFields, limitsFrom, Pages, Result } from "./controls";
import { GoalForm } from "./GoalForm";
import { museCopy as t } from "./copy";

const copy = {
  review: "第 2 步 · 核对并授权", start: "开启持续模式并授权执行", later: "仅保留草稿",
  warning: "确认后会先开启此目标的控制会话，再单独授权执行。即使关闭窗口，助手也可继续工作。预算不限制实际账单，绑定工作区不授予派活权限。",
  watch: "仅在收到匹配的新事件后运行，等待不会顺延截止时间。",
  changed: "目标或版本已变化，已停止授权流程。请查看最新记录后手动操作。",
  stopped: "授权流程未确认完成。请先核对命令回执和目标状态，不要重复提交。",
  details: "查看目标", card: "查看待办", dispatch: "查看派活",
};

type Links = { onCard?: (id: string) => void; onDispatch?: (id: string) => void };

export function GoalPanel({ botId, initialObjective, initialGoalId, ...links }: Links & {
  botId: string; initialObjective?: string; initialGoalId?: string;
}) {
  const [after, move] = useState("");
  const [chosen, select] = useState(initialGoalId ?? "");
  const m = useMuse();
  const [objective, create] = useState(() => m.pending ? undefined : initialObjective);
  const [draft, review] = useState<GoalResult>();
  const creating = objective !== undefined;
  const list = useMuseQuery("GoalList", creating || draft ? null : { botId, after, limit: 20 }, 8000);
  const id = chosen || list.data?.goals[0]?.goalId;
  const goal = useMuseQuery("GoalGet", id && !creating ? { botId, goalId: id } : null, 6000);
  const missing = m.missing("GoalCreate");
  const current = goal.data;
  const invalid = current && (current.goalId !== id || current.botId !== botId || !Number.isSafeInteger(current.revision) || current.revision <= 0);
  return <>
    {!draft && <div className="muse-actions">
      {!creating && !!list.data?.goals.length && <select aria-label={t.goal} value={id} disabled={m.busy} onChange={e => select(e.target.value)}>
        {id && !list.data.goals.some(g => g.goalId === id) && <option value={id}>{id}</option>}
        {list.data.goals.map(g => <option key={g.goalId} value={g.goalId}>{t.state(g.state)} · {g.goalId}</option>)}
      </select>}
      {!creating && <Pages after={after} next={list.data?.next} move={cursor => { move(cursor); select(""); }} />}
      <Button disabled={m.busy || (!creating && (!!missing || !!m.pending))} title={!creating && missing ? t.missing + missing : undefined}
        onClick={() => create(creating ? undefined : "")}>{creating ? t.close : t.createGoal}</Button>
    </div>}
    {!creating && <Result query={list} empty={!id} />}
    {creating ? <GoalForm botId={botId} initialObjective={objective} done={result => {
      if (!result) move("");
      select(result?.goalId ?? ""); review(result); create(undefined);
    }} /> : <>
      <Result query={goal} />
      {current && (invalid
        ? <p role="alert" className="muse-error">{copy.changed}</p>
        : draft ? <GoalReview goal={current} draft={draft} close={() => review(undefined)} />
        : <GoalDetail key={current.goalId} goal={current} {...links} />)}
      {draft && (!current || invalid) &&
        <Button disabled={m.busy} onClick={() => review(undefined)}>{t.close}</Button>}
    </>}
  </>;
}

function GoalReview({ goal, draft, close }: { goal: GoalView; draft: GoalResult; close: () => void }) {
  const m = useMuse();
  const [error, setError] = useState("");
  const missing = m.missing("SessionContinuousSet") || m.missing("GoalAuthorize");
  const changed = goal.revision !== draft.revision || goal.state !== "draft" || goal.enabled;
  const latest = useRef<GoalView | null>(goal);
  useLayoutEffect(() => {
    latest.current = goal;
    return () => { latest.current = null; };
  }, [goal]);
  const expired = goal.budget.limits.deadlineMs <= Date.now();
  const blocked = m.busy || !!m.pending || changed || expired || !!missing || !!error;
  const start = async () => {
    if (blocked) return;
    if (goal.budget.limits.deadlineMs <= Date.now()) return setError(t.over);
    const { botId, goalId, revision } = draft;
    const policy = await m.act("SessionContinuousSet", { botId, goalId, revision, enabled: true });
    // Only this explicit click may continue the chain. A later read or receipt is never a trigger.
    if (!latest.current) return;
    if (!policy) return setError(copy.stopped);
    if (policy.botId !== botId || policy.goalId !== goalId || policy.state !== "draft" || !Number.isSafeInteger(policy.revision) ||
        policy.revision <= revision || latest.current.state !== "draft" ||
        (latest.current.revision !== revision && latest.current.revision !== policy.revision) ||
        goal.budget.limits.deadlineMs <= Date.now()) return setError(copy.changed);
    const result = await m.act("GoalAuthorize", { botId, goalId, revision: policy.revision });
    if (!latest.current) return;
    if (!result || result.botId !== botId || result.goalId !== goalId || !Number.isSafeInteger(result.revision) || result.revision <= policy.revision) {
      setError(copy.stopped);
      return;
    }
    close();
  };
  const problem = error || (changed ? copy.changed : expired ? t.over : missing ? t.missing + missing : "");
  return <section className="muse-section">
    <h2>{copy.review}</h2>
    <p>{goal.objective}</p>
    <Facts rows={[[t.bot, goal.botId], [t.goal, goal.goalId], [t.revision, goal.revision], [t.mode, t.state(goal.mode)],
      [t.workspace, goal.bindingId || t.noBinding], [t.source, goal.source], [t.event, goal.eventType]]} />
    <Contract acceptance={goal.acceptance} limits={goal.budget.limits} />
    <p>{copy.warning}</p>
    {goal.mode === "watch" && <p>{copy.watch}</p>}
    {!m.busy && problem && <p role="alert" className="muse-error">{problem}</p>}
    <div className="muse-actions">
      <Button variant="primary" disabled={blocked} onClick={start}>{copy.start}</Button>
      <Button disabled={m.busy} onClick={close}>{changed || error ? copy.details : copy.later}</Button>
    </div>
  </section>;
}

function GoalDetail({ goal: g, onCard, onDispatch }: { goal: GoalView } & Links) {
  const m = useMuse();
  const [after, move] = useState(0);
  const ref = { botId: g.botId, goalId: g.goalId };
  const control = { ...ref, revision: g.revision };
  const decisions = useMuseQuery("GoalDecisions", { ...ref, after, limit: 15 });
  const effects = useMuseQuery("GoalEffects", g.state === "blocked" ? ref : null);
  const isWaiting = useCallback((j: DispatchView) => j.goalId === g.goalId && !j.resultId && j.state !== "cancelled", [g.goalId]);
  const isPending = useCallback((c: CardView) => c.goalId === g.goalId && c.state === "pending", [g.goalId]);
  const nextDispatch = useCallback((p: DispatchListView) => p.nextCursor && !p.items.some(isWaiting) ? { cursor: p.nextCursor } : undefined, [isWaiting]);
  const nextCard = useCallback((p: CardListView) => p.next && !p.cards.some(isPending) ? { after: p.next } : undefined, [isPending]);
  const dispatches = useMuseQuery("DispatchList", g.state === "waiting_dispatch" ? { botId: g.botId, limit: 50 } : null, 6000, nextDispatch);
  const cards = useMuseQuery("CardList", g.state === "awaiting_card" ? { botId: g.botId, limit: 50 } : null, 6000, nextCard);
  const waiting = dispatches.data?.items.find(isWaiting);
  const card = cards.data?.cards.find(isPending);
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
      {waiting && onDispatch && <Button size="sm" onClick={() => onDispatch(waiting.dispatchId)}>{copy.dispatch}</Button>}
      {card && onCard && <Button size="sm" onClick={() => onCard(card.id)}>{copy.card}</Button>}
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

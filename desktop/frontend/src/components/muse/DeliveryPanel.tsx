import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { Candidate, GoalViewV2 } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Field, Pages, Result } from "./controls";
import { Amount } from "./CandidateFields";
import { DeliveryForm } from "./DeliveryForm";
import { RosterPanel } from "./RosterPanel";
import { EnvelopePanel } from "./EnvelopePanel";
import { VerifiedOrders } from "./VerifiedOrders";
import { Publications } from "./Publications";
import { d, deliveryState, supports } from "./delivery-copy";
import { museCopy as t } from "./copy";

const budgetKeys = [
  ["maxAttempts", t.attempts],
  ["maxRequests", t.requests],
  ["maxTools", t.tools],
  ["maxActiveMs", t.wall],
] as const;

function Budget({ goal: g, stale }: { goal: GoalViewV2; stale: boolean }) {
  const m = useMuse();
  const {
    limits,
    attempts,
    requests,
    tools,
    activeMs,
    reservedRequests,
    reservedTools,
    reservedMs,
    unknownRequests,
    unknownMs,
  } = g.budget;
  const used = [attempts, requests, tools, activeMs];
  const held = [0, reservedRequests, reservedTools, reservedMs];
  const frozen = [0, unknownRequests, 0, unknownMs];
  const exhausted = g.reason === "budget_exhausted" || g.state === "budget_exhausted";
  const status = [
    exhausted && deliveryState("budget_exhausted"),
    held.some(Boolean) && d.reserved,
    (frozen.some(Boolean) || ["waiting_reconcile", "budget_unknown"].includes(g.reason ?? "")) && d.syncing,
    (g.state === "draft" || g.state === "awaiting_card") && d.waiting,
  ].filter(Boolean);
  async function increase(f: FormData) {
    if (!window.confirm(d.budgetChange)) return;
    const n = (name: string) => Number(f.get(name));
    await m.act("GoalBudgetUpdateV2", {
      botId: g.botId,
      goalId: g.goalId,
      expectedRevision: g.revision,
      expectedDigest: g.specDigest,
      before: { limits, maxExtDispatches: n("ext"), maxExtWallMs: n("wall") },
      after: {
        limits: {
          ...limits,
          maxAttempts: n("maxAttempts"),
          maxRequests: n("maxRequests"),
          maxTools: n("maxTools"),
          maxActiveMs: n("maxActiveMs"),
        },
        maxExtDispatches: n("extNext"),
        maxExtWallMs: n("wallNext"),
      },
    });
  }
  return (
    <section className="delivery-group">
      <div className="muse-actions">
        <h2>{t.budget}</h2>
        {status.map((v) => (
          <span className="muse-count" key={String(v)}>
            {v}
          </span>
        ))}
      </div>
      <div className="delivery-budget">
        {budgetKeys.map(([key, label], i) => (
          <div key={key}>
            <strong>{label}</strong>
            <div>
              {t.spent} {used[i]} / {limits[key]}
            </div>
            {held[i] > 0 && (
              <small>
                {t.held} {held[i]}
              </small>
            )}
            {frozen[i] > 0 && (
              <small>
                {t.frozen} {frozen[i]}
              </small>
            )}
          </div>
        ))}
      </div>
      <span className="muse-note">
        {t.deadline} · {new Date(limits.deadlineMs).toLocaleString()}
      </span>
      {supports(m.access.version, 23) && !m.missing("GoalBudgetUpdateV2") && (
        <details>
          <summary>{t.increase}</summary>
          <form
            key={g.revision}
            className="muse-stack"
            onSubmit={(e) => {
              e.preventDefault();
              void increase(new FormData(e.currentTarget));
            }}
          >
            <div className="muse-grid">
              {budgetKeys.map(([key, label]) => (
                <Amount key={key} name={key} title={label} min={limits[key]} value={limits[key]} />
              ))}
            </div>
            <p className="muse-note">{d.extNote}</p>
            <div className="muse-grid">
              <Amount title={`${d.extCount} · ${d.before}`} name="ext" value={0} />
              <Amount title={`${d.extCount} · ${d.after}`} name="extNext" value={0} />
              <Amount title={`${d.extTime} · ${d.before}`} name="wall" value={0} />
              <Amount title={`${d.extTime} · ${d.after}`} name="wallNext" value={0} />
            </div>
            <Button type="submit" disabled={stale || m.busy || !!m.pending}>
              {t.increase}
            </Button>
          </form>
        </details>
      )}
    </section>
  );
}

type Props = { botId: string; onDispatch: (id: string) => void };
function DeliveryGoal({ botId, goalId, onDispatch, initial }: Props & { goalId: string; initial?: Candidate }) {
  const m = useMuse();
  const canPublish = !m.missing("DispatchEvidenceV2") || (supports(m.access.version, 22) && !m.missing("DispatchMerges"));
  const canDelegate = supports(m.access.version, 23) && !m.missing("DelegationList");
  const [page, show] = useState(canPublish && !initial ? "ledger" : "orders");
  const [seed, remember] = useState(initial);
  const query = useMuseQuery("GoalGetV2", { botId, goalId }, 10000);
  const policy = useMuseQuery("SessionContinuousGet", query.data?.state === "draft" ? { botId, goalId } : null);
  const g = query.data;
  if (!g) return <Result query={query} />;
  if (g.botId !== botId || g.goalId !== goalId || g.acceptanceVersion !== 2) return <p role="alert">{d.noGoal}</p>;
  const control = { botId, goalId, revision: g.revision };
  const tabs = [
    ...(canPublish ? [["ledger", d.ledger]] : []),
    ["orders", t.orders],
    ...(canDelegate ? [["env", d.env]] : []),
  ];
  return (
    <div className="muse-stack">
      <div className="muse-row">
        <h2>{goalId}</h2>
        <span className="muse-state">
          {deliveryState(g.state)}
          {g.reason && ` · ${deliveryState(g.reason)}`}
        </span>
      </div>
      <details>
        <summary>
          {d.manageGoal} · {t.revision} {g.revision}
        </summary>
        <Facts
          rows={[
            [t.bind, g.bindingId],
            [t.digest, g.specDigest],
          ]}
        />
        {g.state === "draft" && <Result query={policy} />}
        <div className="muse-actions">
          {g.state === "draft" &&
            policy.data &&
            (policy.data.enabled ? (
              <ActionButton
                op="GoalAuthorize"
                body={control}
                disabled={query.refreshing || policy.refreshing}
                confirm={`${goalId} · ${g.specDigest}\n${t.approvalWarning}`}
              >
                {t.authorize}
              </ActionButton>
            ) : (
              <ActionButton
                op="SessionContinuousSet"
                body={{ ...control, enabled: true }}
                disabled={query.refreshing || policy.refreshing}
                confirm={t.approvalWarning}
              >
                {t.enableContinuous}
              </ActionButton>
            ))}
          {g.state === "ready" && (
            <ActionButton op="GoalPause" body={control} disabled={query.refreshing}>
              {t.pause}
            </ActionButton>
          )}
          {g.state === "paused" && !g.reason?.startsWith("waiting_") && (
            <ActionButton op="GoalResume" body={control} disabled={query.refreshing}>
              {t.resume}
            </ActionButton>
          )}
        </div>
      </details>
      <Budget goal={g} stale={query.refreshing} />
      <div className="muse-actions">
        {tabs.map(([id, label]) => (
          <Button size="sm" key={id} aria-pressed={page === id} disabled={m.busy} onClick={() => show(id)}>
            {label}
          </Button>
        ))}
      </div>
      {page === "ledger" ? (
        <Publications goal={g} stale={query.refreshing} />
      ) : page === "env" ? (
        <EnvelopePanel goal={g} seed={seed} remember={remember} />
      ) : (
        <VerifiedOrders goal={g} seed={seed} remember={remember} start={onDispatch} />
      )}
    </div>
  );
}

export function DeliveryPanel({ botId, onDispatch }: Props) {
  const m = useMuse();
  const [after, move] = useState("");
  const [selected, select] = useState<{ id: string; candidate?: Candidate }>();
  const [choice, choose] = useState("");
  const [view, set] = useState("list");
  const q = useMuseQuery(
    "GoalList",
    !selected && view === "list" && !m.missing("GoalGetV2") ? { botId, after, limit: 12 } : null
  );
  const bindings = useMuseQuery("BotBindingList", !selected ? { botId } : null);
  const active = bindings.data?.bindings.filter((v) => v.state === "active" && v.botId === botId) ?? [];
  const binding = active.find((v) => v.bindingId === choice) ?? (!choice ? active[0] : undefined);
  const canCreate =
    !m.missing("GoalGetV2") &&
    ((supports(m.access.version, 22) && !m.missing("GoalCreateDelivery")) || !m.missing("GoalCreateV2"));
  if (selected)
    return (
      <>
        <div className="muse-actions">
          <Button
            size="sm"
            disabled={m.busy}
            onClick={() => {
              select(undefined);
              set("list");
            }}
          >
            {d.changeGoal}
          </Button>
        </div>
        <DeliveryGoal
          key={selected.id}
          botId={botId}
          goalId={selected.id}
          initial={selected.candidate}
          onDispatch={onDispatch}
        />
      </>
    );
  return (
    <div className="muse-stack">
      <div className="muse-actions">
        <Button size="sm" aria-pressed={view === "list"} disabled={m.busy} onClick={() => set("list")}>
          {d.goals}
        </Button>
        {canCreate && (
          <Button size="sm" aria-pressed={view === "create"} disabled={m.busy} onClick={() => set("create")}>
            {supports(m.access.version, 22) && !m.missing("GoalCreateDelivery") ? d.create : d.createOnly}
          </Button>
        )}
        {supports(m.access.version, 25) && !m.missing("RosterList") && (
          <Button size="sm" aria-pressed={view === "seats"} disabled={m.busy} onClick={() => set("seats")}>
            {d.seats}
          </Button>
        )}
      </div>
      {view === "list" ? (
        <>
          <Result query={q} empty={!q.data?.goals.length} />
          {q.data?.goals.map((g) => (
            <button
              type="button"
              className="muse-row"
              key={g.goalId}
              disabled={m.busy}
              onClick={() => select({ id: g.goalId })}
            >
              <span>
                {g.goalId}
                <small>
                  {t.revision} {g.revision}
                </small>
              </span>
              <span className="muse-state">{deliveryState(g.state)}</span>
            </button>
          ))}
          <Pages after={after} next={q.data?.next} move={move} />
        </>
      ) : (
        <>
          <Result query={bindings} empty={!active.length} />
          {!!active.length && (
            <Field title={t.bindings}>
              <select value={binding?.bindingId ?? ""} disabled={m.busy} onChange={(e) => choose(e.target.value)}>
                {!binding && (
                  <option value="" disabled>
                    {t.bindingLost}
                  </option>
                )}
                {active.map((v) => (
                  <option key={v.bindingId} value={v.bindingId}>
                    {v.workspaceId} · {v.bindingId}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {binding &&
            (view === "seats" ? (
              <RosterPanel key={binding.bindingId} botId={botId} bindingId={binding.bindingId} />
            ) : (
              <DeliveryForm
                key={binding.bindingId}
                kind="goal"
                botId={botId}
                bindingId={binding.bindingId}
                done={(id, candidate) => select({ id, candidate })}
              />
            ))}
        </>
      )}
    </div>
  );
}

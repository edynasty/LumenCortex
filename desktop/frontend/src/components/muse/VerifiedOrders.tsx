import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { Candidate, DispatchBatchResult, DispatchBatchSlot, GoalViewV2, WorkOrderV2 } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Pages, Result } from "./controls";
import { ApprovalMaterial, fieldValue } from "./CandidateFields";
import { DeliveryForm } from "./DeliveryForm";
import { d, deliveryState, supports } from "./delivery-copy";
import { museCopy as t } from "./copy";

export function belongsTo(o: WorkOrderV2, g: GoalViewV2, id: string) {
  return (
    o.botId === g.botId &&
    o.orderId === id &&
    o.spec?.specVersion === 2 &&
    o.spec.goalId === g.goalId &&
    o.spec.bindingId === g.bindingId &&
    !!o.digest &&
    !!o.spec.candidate &&
    o.revision > 0
  );
}

function Review({
  order: o,
  stale,
  pick,
  start,
}: {
  order: WorkOrderV2;
  stale: boolean;
  pick?: () => void;
  start: (id: string) => void;
}) {
  const m = useMuse();
  const s = o.spec;
  const cas = { botId: o.botId, orderId: o.orderId, expectedDigest: o.digest, expectedRevision: o.revision };
  const expired = s.limits.deadlineMs <= Date.now();
  return (
    <section className="muse-section">
      <div className="muse-row">
        <h2>{d.approval}</h2>
        <span className="muse-state">{deliveryState(o.state)}</span>
      </div>
      <Facts
        rows={[
          [d.orderId, o.orderId],
          [t.revision, o.revision],
          [t.digest, o.digest],
          [t.reviewDigest, o.configDigest],
          [d.grantRev, o.grantRevision],
          [t.workspace, o.workspaceId],
          [d.incarnation, o.incarnation],
          [t.bind, s.bindingId],
          [t.goal, s.goalId],
          [t.objective, s.objective],
          [t.scope, fieldValue(s.paths) || t.readOnly],
          [t.harness, s.harness],
          [t.activation, t.state(s.activation)],
          [t.final, s.finalSha256],
        ]}
      />
      <ApprovalMaterial
        candidate={s.candidate}
        baseline={o.baselineAcceptance}
        noCriterion={o.noBusinessAcceptanceCriterion}
        limits={s.limits}
      />
      {expired && <p role="status">{t.over}</p>}
      <div className="muse-actions">
        {o.state === "prepared" && (
          <ActionButton primary op="DispatchAuthorizeV2" body={cas} disabled={stale || expired} confirm={d.reviewWarning}>
            {t.approveOrder}
          </ActionButton>
        )}
        {o.state === "authorized" && (
          <>
            <ActionButton
              primary
              op="DispatchStartV2"
              body={cas}
              disabled={stale || expired}
              confirm={d.singleWarning}
              done={(r) => {
                if (r.dispatchId) start(r.dispatchId);
              }}
            >
              {d.startOne}
            </ActionButton>
            {pick && (
              <Button size="sm" disabled={m.busy || stale || expired} onClick={pick}>
                {d.select}
              </Button>
            )}
          </>
        )}
        {["authorized", "consumed", "template"].includes(o.state) && (
          <ActionButton op="DispatchRevokeV2" body={cas} danger disabled={stale} confirm={t.cancelling}>
            {d.revoke}
          </ActionButton>
        )}
      </div>
    </section>
  );
}

export function VerifiedOrders({
  goal,
  seed,
  start,
  remember,
}: {
  goal: GoalViewV2;
  seed?: Candidate;
  start: (id: string) => void;
  remember: (candidate: Candidate) => void;
}) {
  const m = useMuse();
  const { botId, bindingId } = goal;
  const [id, open] = useState("");
  const [create, compose] = useState(false);
  const [slots, select] = useState<DispatchBatchSlot[]>([]);
  const [batch, receipt] = useState<DispatchBatchResult>();
  const [after, move] = useState("");
  const [history, browse] = useState(false);
  const jobs = useMuseQuery("DispatchList", history ? { botId, cursor: after, limit: 10 } : null);
  const q = useMuseQuery("DispatchWorkOrderV2", id && !create ? { botId, orderId: id } : null);
  const order = q.data && belongsTo(q.data, goal, id) ? q.data : undefined;
  const batchAllowed = supports(m.access.version, 24) && !m.missing("DispatchStartBatch");
  const choose = (value: string) => {
    compose(false);
    open(value);
    browse(false);
  };
  const add = (row: WorkOrderV2) => {
    const slotNo = [1, 2, 3, 4, 5, 6, 7, 8].find((n) => !slots.some((s) => s.slotNo === n));
    if (!slotNo || slots.some((s) => s.orderId === row.orderId)) return;
    select([...slots, { slotNo, orderId: row.orderId, expectedRevision: row.revision, expectedDigest: row.digest }]);
    remember(row.spec.candidate);
    choose("");
    receipt(undefined);
  };
  return (
    <div className="muse-stack">
      <div className="muse-actions">
        {!m.missing("DispatchPrepareOrderV2") && (
          <Button
            size="sm"
            aria-pressed={create}
            onClick={() => {
              if (order) remember(order.spec.candidate);
              compose(!create);
            }}
          >
            {create ? t.close : d.prepare}
          </Button>
        )}
        {!create && (
          <Button size="sm" aria-expanded={history} onClick={() => browse(!history)}>
            {d.allJobs}
          </Button>
        )}
      </div>
      {create ? (
        <DeliveryForm
          kind="order"
          botId={botId}
          bindingId={bindingId}
          goal={goal}
          seed={seed}
          done={(key, candidate) => {
            remember(candidate);
            choose(key);
          }}
        />
      ) : (
        <>
          <p>{d.guide}</p>
          <form
            className="muse-actions"
            onSubmit={(e) => {
              e.preventDefault();
              const input = e.currentTarget.elements.namedItem("order") as HTMLInputElement;
              const next = input.value.trim();
              if (next === id) m.reload();
              else choose(next);
            }}
          >
            <input
              key={id}
              name="order"
              defaultValue={id}
              aria-label={d.orderId}
              placeholder={d.orderId}
              required
              maxLength={128}
            />
            <Button size="sm" type="submit" disabled={m.busy}>
              {d.open}
            </Button>
          </form>
          {history && (
            <section className="muse-section">
              <Result query={jobs} empty={!jobs.data?.items.length} />
              {jobs.data?.items.map((j) => (
                <div className="muse-row" key={j.dispatchId}>
                  <span>
                    {j.orderId}
                    <small>
                      {j.goalId} · {deliveryState(j.state)}
                    </small>
                  </span>
                  {j.goalId === goal.goalId && j.bindingId === bindingId && (
                    <>
                      <Button size="sm" onClick={() => choose(j.orderId)}>
                        {d.read}
                      </Button>
                      <Button size="sm" onClick={() => start(j.dispatchId)}>
                        {t.full}
                      </Button>
                    </>
                  )}
                </div>
              ))}
              <Pages after={after} next={jobs.data?.nextCursor} move={move} />
            </section>
          )}
          <Result query={q} />
          {q.data && !order && <p role="alert">{d.specWarning}</p>}
          {order && (
            <Review
              order={order}
              stale={q.refreshing}
              start={start}
              pick={
                batchAllowed && slots.length < 8 && !slots.some((s) => s.orderId === id) && order.spec.harness === "lcx"
                  ? () => add(order)
                  : undefined
              }
            />
          )}
        </>
      )}
      {batchAllowed && (
        <section className="muse-section">
          <h2>
            {d.batch} · {slots.length}/8
          </h2>
          <p>{d.batchHint}</p>
          {slots.map((slot) => (
            <div className="muse-row" key={slot.slotNo}>
              <span>
                {d.slot} {slot.slotNo} · {slot.orderId} · {t.revision} {slot.expectedRevision}
                <small>{slot.expectedDigest}</small>
              </span>
              <Button size="sm" disabled={m.busy} onClick={() => choose(slot.orderId)}>
                {d.reviewSlot}
              </Button>
              <Button size="sm" disabled={m.busy} onClick={() => select(slots.filter((s) => s !== slot))}>
                {d.removeSlot}
              </Button>
            </div>
          ))}
          {slots.length > 0 && (
            <ActionButton
              op="DispatchStartBatch"
              body={{ botId, bindingId, slots }}
              primary
              confirm={d.reallyStart}
              committed={() => {
                select([]);
                choose("");
              }}
              done={receipt}
            >
              {d.start}
            </ActionButton>
          )}
          {batch && (
            <>
              <h2>
                {d.batchResult} · {batch.batchId}
              </h2>
              {batch.slots.map((s) => (
                <Button key={s.slotNo} size="sm" onClick={() => start(s.dispatchId)}>
                  {d.slot} {s.slotNo} · {s.dispatchId}
                </Button>
              ))}
            </>
          )}
        </section>
      )}
    </div>
  );
}

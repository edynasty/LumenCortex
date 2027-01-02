import { useContext, useState } from "react";
import { TargetContext } from "../../app/hooks/useDeliveryTarget";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { DispatchMergeView, EvidenceV2, GoalViewV2 } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Field, Pages, Result } from "./controls";
import { Amount, oid, text } from "./CandidateFields";
import { CheckoutApply } from "./TargetPanel";
import { belongsTo } from "./VerifiedOrders";
import { d, deliveryState, supports } from "./delivery-copy";
import { museCopy as t } from "./copy";

type Selected = { goal: GoalViewV2; stale: boolean; dispatchId: string; row?: DispatchMergeView };

function Differences({ e }: { e: EvidenceV2 }) {
  const c = e.changes;
  return (
    <div className="delivery-group">
      <h2>{d.files}</h2>
      <p className="muse-note">{c.complete ? d.combined : d.incomplete}</p>
      <Facts
        rows={[
          [t.files, c.files],
          [t.bytes, c.bytes],
          [t.patch, c.patchBytes],
          [t.digest, c.digest],
          [t.executionScope, c.withinScope],
          [t.thresholds, c.withinLimits],
        ]}
      />
      <details>
        <summary>{d.prove}</summary>
        <Facts
          rows={[
            [d.time, e.verifyMsUsed],
            [t.result, deliveryState(e.state)],
            [d.tree, e.certificate?.treeOid],
            [d.guard, e.certificate?.evidenceDigest],
            [d.acceptance, e.acceptanceCertificate?.evidenceDigest],
            [t.digest, e.digest],
          ]}
        />
      </details>
    </div>
  );
}

function Decision({
  row: r,
  stale,
  verified,
  deadline,
}: {
  row: DispatchMergeView;
  stale: boolean;
  verified: boolean;
  deadline: number;
}) {
  const m = useMuse();
  const {
    botId,
    goalId,
    dispatchId,
    mergeId,
    sourceCommit,
    targetRef,
    expectedOldOid,
    revision: expectedRevision,
    fence: expectedFence,
    evidenceDigest,
  } = r;
  const pending = r.state === "pending";
  const locked = stale || m.busy || !!m.pending;
  if (r.state === "outcome_unknown")
    return (
      <section className="delivery-group">
        <p>{d.resolveHelp}</p>
        <Facts rows={[[t.digest, evidenceDigest]]} />
        {mergeId && evidenceDigest && !m.missing("DispatchResolveMerge") && (
          <form
            className="muse-stack"
            onSubmit={(e) => {
              e.preventDefault();
              const actualOid = text(new FormData(e.currentTarget), "observed");
              if (window.confirm(d.verifyIssue))
                void m.act("DispatchResolveMerge", { botId, goalId, mergeId, actualOid, evidenceDigest, expectedFence });
            }}
          >
            <Field title={d.oid}>
              <input name="observed" required pattern={oid} />
            </Field>
            <Button type="submit" disabled={locked}>
              {d.issue}
            </Button>
          </form>
        )}
      </section>
    );
  if (!pending && (!mergeId || !["verifying", "queued", "staged"].includes(r.state))) return null;
  return (
    <div className="muse-stack">
      {pending && !m.missing("DispatchMerge") && (
        <form
          className="muse-stack"
          onSubmit={(e) => {
            e.preventDefault();
            const f = new FormData(e.currentTarget);
            const verifyMs = Number(f.get("verifyMs"));
            const expiryMs = Math.min(deadline, Date.now() + Number(f.get("expiryMs")));
            if (window.confirm(`${d.publishConfirm}\n${targetRef} · ${expectedOldOid}\n${d.source}: ${sourceCommit}`))
              void m.act("DispatchMerge", {
                botId,
                goalId,
                dispatchId,
                sourceCommit,
                targetRef,
                expectedOldOid,
                expectedRevision,
                verifyMs,
                expiryMs,
              });
          }}
        >
          <div className="muse-grid">
            <Amount title={d.publishMs} name="verifyMs" min={1} max={86400000} value={r.verifyMs || 30000} />
            <Amount title={d.expiry} name="expiryMs" min={1} value={300000} />
          </div>
          <Button type="submit" variant="primary" disabled={!verified || locked || deadline <= Date.now()}>
            {d.publish}
          </Button>
        </form>
      )}
      {!m.missing("DispatchCancelMerge") && (
        <ActionButton
          op="DispatchCancelMerge"
          danger
          body={{ botId, goalId, dispatchId, mergeId, sourceCommit, expectedRevision, expectedFence }}
          disabled={stale}
          confirm={d.refuseConfirm}
        >
          {pending ? d.refuse : d.cancelPublish}
        </ActionButton>
      )}
    </div>
  );
}
function RecordView({ goal, dispatchId, row, stale }: Selected) {
  const target = useContext(TargetContext);
  const { botId, goalId } = goal;
  const job = useMuseQuery("DispatchGet", { botId, dispatchId });
  const j = job.data;
  const selected = j?.dispatchId === dispatchId && j.goalId === goalId && j.bindingId === goal.bindingId;
  const work = useMuseQuery("DispatchWorkOrderV2", selected ? { botId, orderId: j.orderId } : null);
  const proof = useMuseQuery("DispatchEvidenceV2", selected && (row || j.resultId) ? { botId, dispatchId } : null);
  const o = selected && work.data && belongsTo(work.data, goal, j.orderId) ? work.data : undefined;
  const e = o && proof.data?.dispatchId === dispatchId && proof.data.orderDigest === o.digest ? proof.data : undefined;
  const c = e?.certificate;
  const candidate = o?.spec.candidate;
  const coherent = c && c.baseOid === candidate?.baseOid && (!row || row.sourceCommit === c.subjectOid);
  const delivered = row?.state === "applied" ? row.candidateOid : undefined;
  const result = target?.result;
  const applied =
    delivered &&
    target?.access?.workspaceId === o?.workspaceId &&
    result?.kind === "apply" &&
    result.value.state === "applied" &&
    result.value.deliveryOid === delivered;
  const invalid = stale || job.refreshing || proof.refreshing || work.refreshing;
  return (
    <section className="muse-stack">
      <div className="delivery-stages">
        <div>
          <strong>{d.candidate}</strong>
          <code>{row?.sourceCommit || c?.subjectOid || (proof.error ? t.unknown : d.unsealed)}</code>
        </div>
        <div>
          <strong>{d.published}</strong>
          <code>{delivered || (row ? deliveryState(row.state) : d.unpublished)}</code>
        </div>
        <div>
          <strong>{d.applied}</strong>
          <code>
            {applied
              ? candidate?.targetBranch
              : target?.pending?.deliveryOid === delivered && delivered
                ? d.syncing
                : d.notApplied}
          </code>
        </div>
      </div>
      <Facts
        rows={[
          [t.dispatchRef, dispatchId],
          [t.reason, row?.reason && deliveryState(row.reason)],
          [t.workspace, o?.workspaceId],
          [d.branch, candidate?.targetBranch],
          [d.base, candidate?.baseOid],
          [d.dest, row?.targetRef],
          [d.old, row?.expectedOldOid],
          [d.targetOid, row?.candidateOid],
          [d.tree, row?.candidateTree],
        ]}
      />
      <Result query={job} />
      <Result query={work} />
      <Result query={proof} />
      {((j && !selected) || (work.data && !o) || (proof.data && (!e || (c && !coherent)))) && (
        <p role="alert">{d.specWarning}</p>
      )}
      {e && <Differences e={e} />}
      {row && <Decision row={row} stale={invalid} verified={!!coherent} deadline={goal.budget.limits.deadlineMs} />}
      {delivered && o && candidate && !invalid && (
        <CheckoutApply
          key={`${o.workspaceId}:${delivered}`}
          workspaceId={o.workspaceId}
          goalId={goalId}
          deliveryOid={delivered}
          targetBranch={candidate.targetBranch}
        />
      )}
    </section>
  );
}

export function Publications({ goal, stale }: { goal: GoalViewV2; stale: boolean }) {
  const m = useMuse();
  const { botId, goalId } = goal;
  const [cursor, set] = useState("");
  const [id, select] = useState("");
  const enabled = supports(m.access.version, 22) && !m.missing("DispatchMerges");
  const page = useMuseQuery("DispatchMerges", enabled && !id ? { botId, goalId, cursor, limit: 8 } : null, 8000);
  const [focus, choose] = useState("");
  const rows = page.data?.items ?? [];
  const row = rows.find((r) => (r.mergeId || r.dispatchId) === focus) ?? rows[0];
  return (
    <div className="muse-stack">
      <p className="muse-note">{d.notReleased}</p>
      <form
        className="muse-actions"
        onSubmit={(e) => {
          e.preventDefault();
          const next = text(new FormData(e.currentTarget), "dispatch");
          if (next === id) m.reload();
          else select(next);
        }}
      >
        <input name="dispatch" required aria-label={t.dispatchRef} placeholder={t.dispatchRef} />
        <Button type="submit" size="sm">
          {d.prove}
        </Button>
        {id && (
          <Button size="sm" onClick={() => select("")}>
            {d.byGoal}
          </Button>
        )}
      </form>
      {id ? (
        <RecordView key={id} dispatchId={id} goal={goal} stale={stale} />
      ) : (
        <>
          {enabled && <Result query={page} empty={!rows.length} />}
          {rows.map((r) => (
            <button
              type="button"
              className="muse-row"
              key={r.mergeId || r.dispatchId}
              aria-pressed={r === row}
              disabled={m.busy}
              onClick={() => choose(r.mergeId || r.dispatchId)}
            >
              <span>{r.dispatchId}</span>
              <span>{r.state === "pending" ? d.pending : deliveryState(r.state)}</span>
            </button>
          ))}
          <Pages
            after={cursor}
            next={page.data?.nextCursor}
            move={(c) => {
              set(c);
              choose("");
            }}
          />
          {row &&
            (row.botId !== botId || row.goalId !== goalId || row.targetRef !== `refs/lcx/delivery/${goalId}` ? (
              <p role="alert">{d.specWarning}</p>
            ) : (
              <RecordView
                key={`${row.dispatchId}:${row.mergeId}:${row.fence}:${row.state}`}
                goal={goal}
                dispatchId={row.dispatchId}
                row={row}
                stale={stale || page.refreshing}
              />
            ))}
        </>
      )}
    </div>
  );
}

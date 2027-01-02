import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { Candidate, GoalViewV2 } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Facts, Pages, Result } from "./controls";
import { ApprovalMaterial, fieldValue } from "./CandidateFields";
import { DeliveryForm } from "./DeliveryForm";
import { d, deliveryState } from "./delivery-copy";
import { museCopy as t } from "./copy";

export function EnvelopePanel({
  goal,
  seed,
  remember,
}: {
  goal: GoalViewV2;
  seed?: Candidate;
  remember: (value: Candidate) => void;
}) {
  const m = useMuse();
  const [after, move] = useState("");
  const [create, compose] = useState(false);
  const [focus, select] = useState("");
  const { botId, goalId, bindingId } = goal;
  const envelopes = useMuseQuery("DelegationList", { botId, goalId, cursor: after, limit: 8 });
  if (create)
    return (
      <div className="muse-stack">
        <Button size="sm" onClick={() => compose(false)}>
          {t.cancel}
        </Button>
        <DeliveryForm
          kind="envelope"
          botId={botId}
          bindingId={bindingId}
          goal={goal}
          seed={seed}
          done={(id, c) => {
            remember(c);
            move("");
            compose(false);
            select(id);
          }}
        />
      </div>
    );
  return (
    <div className="muse-stack">
      {!m.missing("DelegationPrepare") && <Button onClick={() => compose(true)}>{d.newEnv}</Button>}
      {focus && (
        <p role="status">
          {t.receipt}
          {focus}
        </p>
      )}
      <Result query={envelopes} empty={!envelopes.data?.items.length} />
      {envelopes.data?.items.map((v) => {
        const { receipt: r, spec: s } = v;
        if (r.botId !== botId || r.goalId !== goalId || s.goalId !== goalId || s.bindingId !== bindingId)
          return (
            <p key={r.envelopeId} role="alert">
              {d.specWarning}
            </p>
          );
        const cas = {
          botId,
          envelopeId: r.envelopeId,
          expectedRevision: r.revision,
          expectedDigest: r.digest,
          external: s.externalFallback,
        };
        const active = r.state === "active",
          draft = r.state === "draft";
        return (
          <details key={`${r.envelopeId}:${r.revision}`} open={r.envelopeId === focus} className="delivery-group">
            <summary>
              {deliveryState(r.state)} · {r.envelopeId}
            </summary>
            <div className="muse-stack">
              <Facts
                rows={[
                  [t.revision, r.revision],
                  [t.digest, r.digest],
                  [t.workspace, v.workspaceId],
                  [d.incarnation, v.incarnation],
                  [t.client, v.clientId],
                  [d.authority, v.authorityRevision],
                  [d.scope, v.scopeGeneration],
                  [t.until, new Date(r.expiresMs).toLocaleString()],
                  [d.dest, s.targetRef],
                  [d.auto, s.allowAutoMerge],
                  [d.publishMs, s.maxPublishVerifyMs],
                  [t.activation, t.state(s.activation)],
                  [t.harness, s.allowedHarnesses.join(", ")],
                  [t.model, s.model],
                  [t.modeId, s.mode],
                  [t.fallback, s.externalFallback],
                  [t.reviewDigest, v.configDigest],
                  [d.extConfig, v.externalDigest],
                  [d.policy, v.deliveryPolicy],
                  [d.profiles, s.allowedProfiles.join(", ")],
                  [d.cognition, deliveryState(s.maxCognitionMode)],
                  [d.seatAccess, !!s.allowSeatManagement],
                  [d.network, deliveryState(s.networkPolicy)],
                  [t.scope, fieldValue(s.allowedPaths) || t.readOnly],
                  [d.readPaths, fieldValue(s.readOnlyPaths)],
                  [d.protected, fieldValue(s.protectedPaths)],
                ]}
              />
              <ApprovalMaterial
                candidate={s.candidate}
                limits={s.maxPerOrderLimits}
                baseline={v.baselineAcceptance}
                noCriterion={v.noBusinessAcceptanceCriterion}
              />
              <div className="muse-actions">
                {draft && (
                  <ActionButton
                    op="DelegationAuthorize"
                    disabled={envelopes.refreshing || r.expiresMs <= Date.now() || (s.externalFallback && !m.access.external)}
                    body={cas}
                    primary
                    confirm={d.reviewWarning}
                  >
                    {d.grant}
                  </ActionButton>
                )}
                {(draft || active) && (
                  <ActionButton
                    op="DelegationRevoke"
                    body={cas}
                    danger
                    disabled={envelopes.refreshing}
                    confirm={t.cancelling}
                  >
                    {d.revoke}
                  </ActionButton>
                )}
                <Button size="sm" onClick={() => remember(s.candidate)}>
                  {d.cloneRev}
                </Button>
              </div>
            </div>
          </details>
        );
      })}
      <Pages after={after} next={envelopes.data?.nextCursor} move={move} />
    </div>
  );
}

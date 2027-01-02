import { useState } from "react";
import { useMuse } from "../../app/hooks/useMuse";
import type { Candidate, DeliveryCandidate, EnvelopeSpec, GoalViewV2 } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { Deadline, Field, LimitFields, limitsFrom } from "./controls";
import { Amount, CandidateInputs, lines, readCandidate, text } from "./CandidateFields";
import { museCopy as t } from "./copy";
import { d, supports } from "./delivery-copy";

type Context = { botId: string; bindingId: string; seed?: Candidate; done: (id: string, candidate: Candidate) => void } & (
  | { kind: "goal" }
  | { kind: "order" | "envelope"; goal: GoalViewV2 }
);
export function DeliveryForm(props: Context) {
  const { botId, bindingId, kind, seed, done } = props;
  const m = useMuse();
  const seat = supports(m.access.version, 25);
  const canDeliver = supports(m.access.version, 22) && !m.missing("GoalCreateDelivery");
  const [publish, setPublish] = useState(canDeliver);
  const [problem, setProblem] = useState("");
  const [checks, setChecks] = useState(() => Array.from({ length: seed?.allowedChecks?.length || 1 }, (_, i) => i));
  const action =
    kind === "envelope"
      ? "DelegationPrepare"
      : kind === "order"
        ? "DispatchPrepareOrderV2"
        : publish
          ? "GoalCreateDelivery"
          : "GoalCreateV2";
  const max = props.kind === "goal" ? undefined : props.goal.budget.limits;
  async function submit(f: FormData) {
    setProblem("");
    let candidate: DeliveryCandidate;
    try {
      candidate = readCandidate(f, checks);
    } catch (e) {
      setProblem(e instanceof Error ? e.message : d.invalid);
      return;
    }
    const objective = text(f, "objective");
    if (props.kind === "goal") {
      if (!window.confirm(d.freeze)) return;
      const r = await m.act(publish ? "GoalCreateDelivery" : "GoalCreateV2", {
        botId,
        bindingId,
        mode: "continuous",
        objective,
        acceptance: candidate,
        limits: limitsFrom(f),
      });
      if (r) done(r.goalId, candidate);
      return;
    }
    const { goalId, revision } = props.goal;
    const limits = {
      maxRequests: Number(f.get("requests")),
      maxTools: Number(f.get("calls")),
      maxWallMs: Number(f.get("wall")),
      verifyMs: Number(f.get("verify")),
      deadlineMs: Date.parse(text(f, "deadline")),
      maxChangedFiles: Number(f.get("files")),
      maxChangeBytes: Number(f.get("bytes")),
      maxPatchBytes: Number(f.get("patch")),
    };
    const activation = text(f, "activation"),
      paths = lines(f, "paths");
    if (props.kind === "order") {
      const r = await m.act("DispatchPrepareOrderV2", {
        botId,
        spec: { specVersion: 2, goalId, bindingId, harness: "lcx", activation, objective, paths, candidate, limits },
      });
      if (r) done(r.orderId, candidate);
    } else {
      const spec: EnvelopeSpec = {
        goalId,
        bindingId,
        targetRef: `refs/lcx/delivery/${goalId}`,
        candidate,
        activation,
        allowedPaths: paths,
        readOnlyPaths: lines(f, "readPaths"),
        protectedPaths: candidate.protectedPaths,
        maxPerOrderLimits: limits,
        expiresMs: limits.deadlineMs,
        allowedHarnesses: ["lcx"],
        allowedProfiles: seat ? lines(f, "profiles") : ["default"],
        networkPolicy: "disabled",
        externalFallback: false,
        allowAutoMerge: f.has("auto"),
        maxPublishVerifyMs: Number(f.get("publishMs")),
        allowSeatManagement: seat ? f.has("seats") : undefined,
        maxCognitionMode: seat ? (text(f, "cognition") as EnvelopeSpec["maxCognitionMode"]) : "disabled",
      };
      const r = await m.act("DelegationPrepare", { botId, expectedRevision: revision, spec });
      if (r) done(r.envelopeId, candidate);
    }
  }
  return (
    <form
      className="muse-stack"
      onSubmit={(e) => {
        e.preventDefault();
        void submit(new FormData(e.currentTarget));
      }}
    >
      <p>{d.preparing}</p>
      {kind === "goal" && canDeliver && !m.missing("GoalCreateV2") && (
        <label>
          <input type="checkbox" checked={!publish} onChange={(e) => setPublish(!e.target.checked)} /> {d.only}
        </label>
      )}
      {kind !== "envelope" && (
        <Field title={t.objective}>
          <textarea name="objective" rows={3} required maxLength={8192} />
        </Field>
      )}
      <CandidateInputs seed={seed} keys={checks} change={setChecks} />
      {kind === "goal" ? (
        <LimitFields />
      ) : (
        <>
          <Field title={t.paths}>
            <textarea name="paths" />
          </Field>
          <Field title={t.activation}>
            <select name="activation">
              <option value="ready_only">{t.state("ready_only")}</option>
              <option value="managed">{t.state("managed")}</option>
            </select>
          </Field>
          <h2>{d.limits}</h2>
          <div className="muse-grid">
            <Amount name="requests" title={t.requests} min={1} max={1000000} value={Math.min(4, max!.maxRequests)} />
            <Amount name="calls" title={t.tools} max={1000000} value={Math.min(3, max!.maxTools)} />
            <Amount name="wall" title={t.wall} min={1} max={86400000} value={Math.min(60000, max!.maxActiveMs)} />
            <Amount name="verify" title={d.verifyMs} min={1} max={86400000} value={120000} />
            <Amount name="files" title={t.files} max={100000} value={10} />
            <Amount name="bytes" title={t.bytes} max={1073741824} value={1048576} />
            <Amount name="patch" title={t.patch} max={1073741824} value={1048576} />
            <Deadline ms={max!.deadlineMs} />
          </div>
        </>
      )}
      {kind === "envelope" && (
        <>
          <h2>{d.windows}</h2>
          <p>{d.policyLocked}</p>
          <Field title={d.readPaths}>
            <textarea placeholder={d.lines} name="readPaths" />
          </Field>
          <label>
            <input type="checkbox" name="auto" /> {d.auto}
          </label>
          <Amount name="publishMs" title={d.publishMs} min={1} max={86400000} value={120000} />
          {seat && (
            <>
              <Field title={d.profiles}>
                <textarea name="profiles" defaultValue="default" required />
              </Field>
              <label>
                <input type="checkbox" name="seats" /> {d.seatAccess}
              </label>
              <Field title={d.cognition}>
                <select name="cognition">
                  <option value="disabled">{d.none}</option>
                  <option value="read_only">{d.recall}</option>
                  <option value="read_propose">{d.propose}</option>
                </select>
              </Field>
            </>
          )}
        </>
      )}
      {problem && <p role="alert">{problem}</p>}
      <Button variant="primary" type="submit" disabled={m.busy || !!m.pending || !!m.missing(action)}>
        {kind === "goal" ? t.createGoal : kind === "order" ? t.prepare : d.draftEnv}
      </Button>
    </form>
  );
}

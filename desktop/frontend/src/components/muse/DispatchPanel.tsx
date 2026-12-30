import { useState } from "react";
import { useMuse, useMuseQuery } from "../../app/hooks/useMuse";
import type { DispatchHarnessView, DispatchView, WorkOrderView } from "../../lib/muse-types";
import { Button } from "../primitives/Button";
import { ActionButton, Deadline, Facts, Field, Pages, Result } from "./controls";
import { museCopy as t } from "./copy";

export function DispatchPanel({ botId, initialDispatchId }: { botId: string; initialDispatchId?: string }) {
  const [tab, change] = useState<"dispatches" | "orders" | "newOrder">("dispatches");
  const [cursor, move] = useState("");
  const [selected, select] = useState(initialDispatchId ?? "");
  const jobs = useMuseQuery("DispatchList", tab === "dispatches" && !selected ? { botId, cursor, limit: 15 } : null, 5000);
  const orders = useMuseQuery("DispatchWorkOrder", tab === "orders" ? { botId, cursor: selected ? undefined : cursor, orderId: selected || undefined, limit: 10 } : null);
  function show(next: typeof tab, id = "") { change(next); move(""); select(id); }
  return <>
    <div className="muse-actions">{(["dispatches", "orders", "newOrder"] as const).map(k => <Button key={k} aria-pressed={tab === k && !selected} onClick={() => show(k)}>{t[k]}</Button>)}</div>
    {tab === "newOrder" ? <OrderForm botId={botId} done={id => show("orders", id)} /> : tab === "orders" ? <>
      <Result query={orders} empty={!orders.data?.orders.length} />
      {orders.data?.orders.map(o => <Order key={o.orderId} botId={botId} order={o} started={id => show("dispatches", id)} />)}
      {!selected && <Pages after={cursor} next={orders.data?.nextCursor} move={move} />}
    </> : selected ? <Execution key={selected} botId={botId} id={selected} /> : <>
      <Result query={jobs} empty={!jobs.data?.items.length} />
      {jobs.data?.items.map(j => <button className="muse-row" key={j.dispatchId} onClick={() => select(j.dispatchId)}>
        <span><strong>{j.harness} · {j.dispatchId}</strong><small>{j.goalId} · {j.bindingId}</small></span>
        <span className="muse-state">{j.permission ? t.live : t.state(j.state)}</span>
      </button>)}
      <Pages after={cursor} next={jobs.data?.nextCursor} move={move} />
    </>}
  </>;
}

function Order({ botId, order: o, started }: { botId: string; order: WorkOrderView; started?: (id: string) => void }) {
  const s = o.spec, l = s.limits;
  const decision = { botId, orderId: o.orderId, expectedOrderRevision: o.revision, expectedDigest: o.digest };
  return <article className="muse-section">
    <div className="muse-actions"><h2>{o.orderId}</h2><span className="muse-state">{t.state(o.state)}</span></div>
    <p>{s.objective}</p>
    <Facts rows={[[t.goal, s.goalId], [t.target, s.bindingId], [t.revision, o.revision], [t.digest, o.digest], [t.grant, o.grantId], [t.tabs.routines, o.routineId],
      [t.harness, s.harness], [t.model, s.model], [t.modeId, s.mode], [t.activation, t.state(s.activation)], [t.scope, s.paths?.join(", ") || t.readOnly], [t.final, s.finalSha256],
      [t.requests, l.externalFallback ? t.unknown : l.maxRequests], [t.tools, l.externalFallback ? t.unknown : l.maxTools], [t.wall, l.maxWallMs], [t.deadline, new Date(l.deadlineMs).toLocaleString()],
      [t.files, l.maxChangedFiles], [t.bytes, l.maxChangeBytes], [t.patch, l.maxPatchBytes]]} />
    <Facts rows={[[t.reviewDigest, o.configDigest]]} />
    {l.externalFallback && <p className="muse-note">{t.fallback}</p>}
    <div className="muse-actions">
      {o.state === "prepared" && <ActionButton op="DispatchAuthorize" body={decision} primary confirm={t.approvalWarning}>{t.approveOrder}</ActionButton>}
      {started && o.state === "authorized" && <ActionButton op="DispatchStart" primary confirm={t.approvalWarning} body={{ botId, bindingId: s.bindingId, workOrderRef: o.orderId, expectedOrderRevision: o.revision, harness: s.harness }} done={r => { if (r.dispatchId) started(r.dispatchId); }}>{t.dispatch}</ActionButton>}
      {o.grantId && o.state !== "revoked" && <ActionButton op="DispatchRevoke" body={decision} confirm={t.revokeHint}>{t.revoke}</ActionButton>}
    </div>
  </article>;
}

function OrderForm({ botId, done }: { botId: string; done: (id: string) => void }) {
  const m = useMuse();
  const [after, move] = useState("");
  const [cursor, page] = useState("");
  const [bindingId, choose] = useState("");
  const [probe, setProbe] = useState<DispatchHarnessView>();
  const [harness, setHarness] = useState("lcx");
  const goals = useMuseQuery("GoalList", { botId, after, limit: 25 });
  const workspaces = useMuseQuery("BotWorkspaceList", { botId, cursor, limit: 25, includeBlocked: true });
  const catalog = useMuseQuery("DispatchHarnesses", bindingId ? { botId, bindingId } : null);
  const external = harness === "omp";
  const current = catalog.data?.harnesses.find(h => h.harness === harness);
  const info = external && probe && probe.configDigest === current?.configDigest ? probe : current;
  return <form className="muse-section" onSubmit={async e => {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    const text = (name: string) => String(form.get(name) ?? "").trim();
    const result = await m.act("DispatchPrepareOrder", { botId, spec: {
      goalId: text("goal"), bindingId, harness, objective: text("objective"), finalSha256: text("hash"), activation: text("activation"),
      paths: text("paths").split("\n").map(p => p.trim()).filter(Boolean), model: external ? info?.model : undefined, mode: external ? info?.mode : undefined,
      limits: { maxRequests: Number(form.get("requests")), maxTools: Number(form.get("tools")), maxWallMs: Number(form.get("wall")), deadlineMs: Date.parse(text("deadline")),
        maxChangedFiles: Number(form.get("files")), maxChangeBytes: Number(form.get("bytes")), maxPatchBytes: Number(form.get("patch")), externalFallback: form.has("fallback") },
    } });
    if (result?.orderId) done(result.orderId);
  }}>
    <h2>{t.newOrder}</h2><p className="muse-note">{t.noMerge}</p>
    <Result query={goals} /><Result query={workspaces} />
    <Field title={t.goal}><select required name="goal" key={after} defaultValue=""><option value="">{t.choose}</option>{goals.data?.goals.map(g => <option value={g.goalId} key={g.goalId}>{t.state(g.state)} · {g.goalId}</option>)}</select></Field>
    <Pages after={after} next={goals.data?.next} move={move} />
    <Field title={t.target}><select required disabled={m.busy} value={bindingId} onChange={e => { choose(e.target.value); setProbe(undefined); setHarness("lcx"); }}>
      <option value="">{t.choose}</option>{workspaces.data?.items.map(b => <option key={b.bindingId} disabled={b.availability !== "ready"} value={b.bindingId}>{b.workspaceId} · {t.state(b.availability)} {b.blockedReason}</option>)}
    </select></Field>
    <Pages after={cursor} next={workspaces.data?.nextCursor} move={c => { page(c); choose(""); setProbe(undefined); }} />
    <Result query={catalog} />
    <div className="muse-grid">
      <Field title={t.harness}><select value={harness} disabled={m.busy || !current} onChange={e => { setHarness(e.target.value); setProbe(undefined); }}>
        {catalog.data?.harnesses.map(h => <option key={h.harness} value={h.harness} disabled={!h.registered}>{h.harness} · {t.state(h.reason)}</option>)}
      </select></Field>
      <Field title={t.activation}><select name="activation"><option value="ready_only">{t.state("ready_only")}</option><option value="managed">{t.state("managed")}</option></select></Field>
    </div>
    {external && <Probe key={bindingId} botId={botId} bindingId={bindingId} update={setProbe} />}
    {info && <Facts rows={[[t.registered, info.registered], [t.probed, info.probed], [t.availableAt, info.probedMs ? new Date(info.probedMs).toLocaleString() : undefined], [t.confirmed, info.confirmed],
      [t.model, info.model], [t.modeId, info.mode], [t.available, info.admissible], [t.reason, t.state(info.reason)]]} />}
    <Field title={t.objective}><textarea name="objective" rows={3} required /></Field>
    <Field title={t.final}><input name="hash" pattern="sha256:[a-f0-9]{64}" required /></Field>
    <Field title={t.paths}><textarea name="paths" rows={2} /></Field>
    <div className="muse-grid">
      {!external && <><Field title={t.requests}><input type="number" name="requests" defaultValue={1} min={1} required /></Field><Field title={t.tools}><input type="number" name="tools" defaultValue={0} min={0} required /></Field></>}
      <Field title={t.wall}><input type="number" name="wall" defaultValue={60000} min={1} max={86400000} required /></Field>
      <Deadline />
      {(["files", "bytes", "patch"] as const).map(name => <Field key={name} title={t[name]}><input type="number" name={name} defaultValue={0} min={0} required /></Field>)}
    </div>
    {external && <label><input type="checkbox" name="fallback" required /> {t.fallback}</label>}
    <Button variant="primary" type="submit" disabled={m.busy || !!m.pending || !current?.registered || !info?.confirmed || !!m.missing("DispatchPrepareOrder")}>{t.prepare}</Button>
  </form>;
}

function Probe({ botId, bindingId, update }: { botId: string; bindingId: string; update: (v?: DispatchHarnessView) => void }) {
  const [model, setModel] = useState("");
  const [mode, setMode] = useState("");
  const { busy } = useMuse();
  return <div className="muse-actions">
    <input disabled={busy} aria-label={t.model} placeholder={t.model} value={model} onChange={e => { setModel(e.target.value); update(); }} />
    <input disabled={busy} aria-label={t.modeId} placeholder={t.modeId} value={mode} onChange={e => { setMode(e.target.value); update(); }} />
    <ActionButton op="DispatchProbe" body={{ botId, bindingId, model: model || undefined, mode: mode || undefined }} done={update}>{t.probe}</ActionButton>
  </div>;
}

function Execution({ botId, id }: { botId: string; id: string }) {
  const ref = { botId, dispatchId: id };
  const read = useMuseQuery("DispatchGet", ref, 2500);
  const j = read.data;
  const evidence = useMuseQuery("DispatchEvidence", j?.resultId ? ref : null);
  const effects = useMuseQuery("DispatchEffects", j?.state === "blocked" || j?.state === "reconciling" ? ref : null);
  const history = useMuseQuery("DispatchHistory", j ? ref : null, j && !j.resultId ? 5000 : 0);
  const contract = useMuseQuery("DispatchWorkOrder", j ? { botId, orderId: j.orderId } : null);
  const e = evidence.data, o = contract.data?.orders[0];
  if (!j) return <Result query={read} />;
  const p = j.permission;
  return <>
    {p && <section className="muse-section muse-live"><h2>{t.live} · {p.title}</h2><p>{t.liveHint}</p>
      <div className="muse-actions">{p.options.map(decision => <ActionButton key={p.permissionId + decision} op="DispatchAnswerPermission" body={{ ...ref, decision, permissionId: p.permissionId, fence: p.fence, sessionId: p.target.sessionId, runId: p.target.runId, epoch: p.target.epoch }}>{decision === "allow_once" ? t.allow : t.deny}</ActionButton>)}</div>
    </section>}
    <section className="muse-section">
      <div className="muse-actions"><h2>{j.harness} · {id}</h2><span className="muse-state">{t.state(j.state)}</span></div>
      <Facts rows={[[t.goal, j.goalId], [t.order, j.orderId], [t.control, j.controlRevision], [t.reason, j.reason], [t.target, j.target?.workspaceId ?? j.bindingId],
        [t.started, j.startedMs ? new Date(j.startedMs).toLocaleString() : undefined], [t.countdown, j.resultId ? undefined : Math.max(0, Math.ceil((j.deadlineMs - Date.now()) / 1000))],
        ["Session", j.target?.sessionId], ["Run", j.target?.runId], ["Epoch", j.target?.epoch], [t.checkout, j.target?.checkoutId]]} />
      {!["succeeded", "failed", "cancelled", "blocked", "cancelling"].includes(j.state) && <Controls botId={botId} job={j} />}
      <Result query={effects} />
      {effects.data?.resolution === "abandon" && <p>{t.acknowledged}</p>}
      {effects.data?.requiresReview && <><p>{t.frozenHint}</p>{j.state === "blocked" && <ActionButton op="DispatchEffectResolve" body={{ ...ref, expectedControlRevision: j.controlRevision, reason: "abandon" }} confirm={t.effectWarning}>{t.abandon}</ActionButton>}</>}
    </section>
    <Result query={evidence} />
    {e && <section className="muse-section"><h2>{t.evidence}</h2>
      <Facts rows={[[t.executionScope, e.changes.complete ? e.changes.withinScope : t.unknown], [t.thresholds, e.changes.complete ? e.changes.withinLimits : t.unknown]]} />
      <Facts rows={[[t.stateLabel, t.state(e.state)], [t.reason, e.reason], [t.actual, e.harness], [t.confirmed, e.settingsConfirmed], [t.model, e.settingsConfirmed ? o?.spec.model : t.unknown], [t.modeId, e.settingsConfirmed ? o?.spec.mode : t.unknown],
        [t.stopReason, e.stopReason], [t.exit, e.harness === "omp" ? e.exitCode ?? t.unknown : undefined], [t.forced, e.forced], [t.cleanup, e.cleanupConfirmed], [t.verify, e.verified], [t.metering, t.state(e.accounting)],
        [t.requests, e.requests ?? t.unknown], [t.tools, e.tools ?? t.unknown], [t.wall, e.wallMs], [t.files, e.changes.complete ? e.changes.files : t.unknown], [t.bytes, e.changes.complete ? e.changes.bytes : t.unknown],
        [t.patch, e.changes.complete ? e.changes.patchBytes : t.unknown], [t.final, e.finalSha256], [t.digest, e.digest]]} />
    </section>}
    <Result query={contract} />{o && <details><summary>{t.order}</summary><Order botId={botId} order={o} /></details>}
    <section className="muse-section"><h2>{t.history}</h2><Result query={history} />
      {history.data?.events.map((event, i) => <div className="muse-row" key={i}><span>{new Date(event.atMs).toLocaleString()}</span><span>{t.state(event.state)} · {event.reason || event.revision}</span></div>)}
    </section>
  </>;
}

function Controls({ botId, job: j }: { botId: string; job: DispatchView }) {
  const [text, edit] = useState("");
  const [submitted, set] = useState("");
  const control = { botId, dispatchId: j.dispatchId, expectedControlRevision: j.controlRevision };
  const { busy } = useMuse();
  return <>
    {j.harness === "lcx" && j.state === "running" && <>
      <Field title={t.instruction}><textarea disabled={busy} value={text} onChange={e => { edit(e.target.value); set(""); }} /></Field>
      <div className="muse-actions"><ActionButton op="DispatchInstruction" disabled={!text.trim() || !!submitted} body={{ ...control, instruction: text }} done={r => set(r.instructionId ?? "")}>{t.stage}</ActionButton>
        {submitted && <ActionButton op="DispatchSteer" body={{ ...control, instructionRef: submitted }} done={() => { edit(""); set(""); }}>{t.steer}</ActionButton>}</div>
    </>}
    {j.harness !== "lcx" && <p>{t.noSteer}</p>}
    <ActionButton op="DispatchCancel" body={{ ...control, reason: "owner_request" }} confirm={t.cancelling}>{t.stop}</ActionButton>
  </>;
}

import { useEffect, useId, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { RecoveryCapabilities, RecoveryPlanEntry, RecoveryWriteVerb, RecoverySubject, RecoveryCommandRef, RecoveryEffect, RecoveryObservation, RecoveryCurrentEffect, RecoveryWriteRequest } from "../../types";
import { Button } from "../primitives/Button";
import { ChildRecoveryEvidence, ChildRecoveryDecision } from "./ChildRecoveryEvidence";
import "./child-recovery.css";

export type ChildRecoveryLabels = AppCopy["childRecovery"];
type Props = { generation: number; parentId: string; childId: string; labels: ChildRecoveryLabels };
const writes: readonly RecoveryWriteVerb[] = ["inspect", "review", "reconcile", "authorize", "recover"];

function RecoveryActions({ capabilities, labels, generation, parentId, childId, subject }: { capabilities: RecoveryCapabilities | null | undefined; labels: ChildRecoveryLabels; generation: number; parentId: string; childId: string; subject?: RecoverySubject }) {
  const [effects, setEffects] = useState<RecoveryEffect[]>([]);
  const [records, setRecords] = useState<RecoveryObservation[]>([]);
  const [selected, setSelected] = useState<{ record: RecoveryObservation; current: RecoveryCurrentEffect } | null>(null);
  const [disposition, setDisposition] = useState("");
  const [action, setAction] = useState("resume");
  const [authorization, setAuthorization] = useState<RecoveryCommandRef | undefined>();
  const [pending, setPending] = useState(false);
  const [outcomes, setOutcomes] = useState<Record<string, string>>({});
  const [unknown, setUnknown] = useState<Record<string, RecoveryCommandRef>>({});
  const [stale, setStale] = useState(false);
  const reasonId = useId();
  const subjectKey = subject ? JSON.stringify(subject) : "";
  useEffect(() => {
    setEffects([]); setRecords([]); setSelected(null); setAuthorization(undefined); setUnknown({}); setOutcomes({}); setStale(false);
    if (!subject) return;
    let cancelled = false;
    void bridge.recoveryChildEffects(generation, subject).then((page) => { if (!cancelled) setEffects(page.effects); }).catch(() => {});
    void bridge.recoveryChildInspections(generation, subject).then((page) => { if (!cancelled) setRecords(page.records); }).catch(() => {});
    return () => { cancelled = true; };
  }, [generation, subjectKey]);
  // The daemon accepts only the namespace its handshake issued; one click mints one command id in it.
  const namespace = capabilities?.commandNamespace ?? "";
  function freshRef(verb: string): RecoveryCommandRef { return { commandNamespace: namespace, commandId: `recovery-${verb}-${crypto.randomUUID()}` }; }
  async function send(verb: RecoveryWriteVerb, req: RecoveryWriteRequest) {
    if (pending || !namespace) return;
    const ref = freshRef(verb);
    const fn = { inspect: bridge.recoveryChildInspectCommand, review: bridge.recoveryChildReviewCommand, reconcile: bridge.recoveryChildReconcileCommand, authorize: bridge.recoveryChildAuthorizeCommand, recover: bridge.recoveryChildRecoverCommand }[verb];
    setPending(true);
    try {
      const result = await fn(generation, ref, req);
      setOutcomes((prior) => ({ ...prior, [verb]: JSON.stringify(result) }));
      setUnknown((prior) => { const next = { ...prior }; delete next[verb]; return next; });
      if (verb === "authorize") {
        const resultObject = result.result as { authorization?: RecoveryCommandRef };
        if (resultObject.authorization) setAuthorization(resultObject.authorization);
      }
    } catch (error) {
      const message = String(error);
      setOutcomes((prior) => ({ ...prior, [verb]: message }));
      if (/OUTCOME_UNKNOWN|outcome.?unknown|UNAVAILABLE|DEADLINE_EXCEEDED/.test(message)) setUnknown((prior) => ({ ...prior, [verb]: ref }));
      if (/STALE_EPOCH|stale-subject|STALE_SUBJECT/.test(message)) setStale(true);
    } finally { setPending(false); }
  }
  async function review(recordId: string) {
    if (!subject) return;
    try { setSelected(await bridge.recoveryChildInspection(generation, subject, recordId)); }
    catch (error) { setOutcomes((prior) => ({ ...prior, review: String(error) })); }
  }
  async function checkResult(verb: string) {
    const ref = unknown[verb]; if (!ref) return;
    try {
      const result = await bridge.recoveryChildDecision(generation, parentId, childId, ref);
      setOutcomes((prior) => ({ ...prior, [verb]: JSON.stringify(result) }));
      if (result.state !== "unknown") setUnknown((prior) => { const next = { ...prior }; delete next[verb]; return next; });
    } catch (error) { setOutcomes((prior) => ({ ...prior, [verb]: String(error) })); }
  }
  const usable = (verb: RecoveryWriteVerb) => capabilities?.transport !== "embedded" && Boolean(namespace) && !!capabilities?.[verb].supported && !!capabilities[verb].available && !!capabilities[verb].permitted;
  const run = (verb: RecoveryWriteVerb, extra: Record<string, unknown> = {}) => subject && !stale && void send(verb, { ...subject, ...extra });
  return <div className="child-recovery-group">
    {capabilities?.transport === "embedded" && <p id={reasonId} className="tp-pane-muted">{labels.embedded}</p>}
    {effects.map((effect) => <div key={effect.executionId} className="child-recovery-record"><span>{effect.tool} · {effect.executionId}</span><Button size="sm" disabled={!usable("inspect") || pending} onClick={() => run("inspect", { executionId: effect.executionId })}>{labels.actions.inspect}</Button></div>)}
    {records.filter((record) => record.kind === "inspection").map((record) => <div key={record.recordId} className="child-recovery-record"><span>{record.recordId} · {record.executionId}</span><Button size="sm" disabled={!usable("review") || pending || stale} onClick={() => void review(record.recordId)}>{labels.actions.review}</Button></div>)}
    {selected && <div className="child-recovery-group"><span>{selected.record.recordId} · {selected.record.evidenceDigest}</span><label>{labels.dispositionLabel}<select value={disposition} onChange={(event) => setDisposition(event.target.value)}><option value="">{labels.chooseDisposition}</option>{Object.entries(labels.dispositions).map(([key, value]) => <option key={key} value={key}>{value}</option>)}</select></label><Button size="sm" disabled={!usable("review") || pending || stale || !disposition} onClick={() => run("review", { executionId: selected.record.executionId, inspectionId: selected.record.recordId, expectedEvidenceDigest: selected.record.evidenceDigest, expectedReviewId: selected.current.latestReviewId ?? null, disposition })}>{labels.actions.review}</Button></div>}
    <Button size="sm" disabled={!usable("reconcile") || !subject || pending || stale} onClick={() => run("reconcile")}>{labels.actions.reconcile}</Button>
    <Button size="sm" disabled={!usable("authorize") || !subject || pending || stale} onClick={() => run("authorize", { action: "resume", confirmWorktreeDigest: "" })}>{labels.actions.authorize}</Button>
    <label>{labels.recoveryActionLabel}<select value={action} onChange={(event) => setAction(event.target.value)}>{Object.entries(labels.recoveryActions).map(([key, value]) => <option key={key} value={key === "reexplore" ? "re-explore" : key}>{value}</option>)}</select></label>
    <Button size="sm" disabled={!usable("recover") || !subject || pending || stale || (action === "resume" && !authorization)} onClick={() => { if (action === "abandon" && !window.confirm(labels.confirmAbandon)) return; run("recover", { action, ...(action === "resume" && authorization ? { authorization } : {}) }); }}>{labels.actions.recover}</Button>
    {Object.entries(unknown).map(([verb]) => <Button key={verb} size="sm" disabled={pending} onClick={() => void checkResult(verb)}>{labels.checkResult}: {labels.actions[verb as RecoveryWriteVerb]}</Button>)}
    {Object.entries(outcomes).map(([verb, outcome]) => <pre key={verb} className="child-recovery-record" role="status">{labels.actions[verb as RecoveryWriteVerb]}: {outcome}</pre>)}
  </div>;
}

function RecoveryReadout({ generation, parentId, childId, labels }: Props) {
  const [plan, setPlan] = useState<RecoveryPlanEntry | null>();
  const [failure, setFailure] = useState("");
  const [capabilities, setCapabilities] = useState<RecoveryCapabilities | null>();
  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const status = await bridge.recoveryChildCapabilityStatus(generation);
        if (!cancelled) setCapabilities(status);
      } catch {
        if (!cancelled) setCapabilities(null);
      }
    })();
    void (async () => {
      try {
        let cursor = "";
        do {
          const page = await bridge.recoveryChildPlan(generation, parentId, cursor);
          if (cancelled) return;
          const entry = page.entries.find((item) => item.childId === childId);
          if (entry) { setPlan(entry); return; }
          cursor = page.next ?? "";
        } while (cursor);
        setPlan(null);
      } catch (error) {
        if (!cancelled) setFailure(String(error));
      }
    })();
    return () => { cancelled = true; };
  }, [generation, parentId, childId]);

  const reason = plan?.reason;
  const planReasons: Readonly<Record<string, string>> = labels.planReasons;
  return (
    <>
      {failure ? <p className="tp-pane-error" role="alert">{labels.readError}: {failure}</p>
        : plan === undefined ? <p className="tp-pane-muted" role="status">{labels.loading}</p>
        : !plan ? <p className="tp-pane-muted">{labels.noPlan}</p>
        : <p className="tp-pane-muted">{reason && (planReasons[reason] ?? reason)}</p>}
      {plan?.faultRecoveriesRemaining !== undefined && (
        <p className="tp-pane-muted">{labels.faultRemaining}: {plan.faultRecoveriesRemaining}</p>
      )}
      {plan?.worktreeDigest && <p className="tp-pane-muted">{labels.worktreeDigestLabel}: <code>{plan.worktreeDigest}</code></p>}
      <RecoveryActions capabilities={capabilities} labels={labels} generation={generation} parentId={parentId} childId={childId} subject={plan?.subject} />
      {plan?.subject ? <ChildRecoveryEvidence generation={generation} subject={plan.subject} labels={labels} />
        : plan && <p className="tp-pane-muted">{labels.noSubject}</p>}
      <ChildRecoveryDecision generation={generation} parentId={parentId} childId={childId} labels={labels} />
    </>
  );
}

export function ChildRecoveryPanel(props: Props) {
  const { generation, parentId, childId, labels } = props;
  const [open, setOpen] = useState(false);
  const [refresh, setRefresh] = useState(0);
  return (
    <details className="child-recovery" onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>{labels.title}</summary>
      {open && <div className="child-recovery-body">
        <Button size="sm" onClick={() => setRefresh((version) => version + 1)}>{labels.refresh}</Button>
        {/* Keyed by the owner so another generation, parent or child never sees this child's reads. */}
        <RecoveryReadout key={`${generation}\u0000${parentId}\u0000${childId}\u0000${refresh}`} {...props} />
      </div>}
    </details>
  );
}

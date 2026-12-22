import { useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
import type { EvalKernel, EvalKernelInspection, EvalKernelResult } from "../../lib/eval-kernel-types";
import { Button } from "../primitives/Button";
import "./runtime-inspector.css";

/** While its own cell runs, the panel reads the kernels at this interval to learn the request to interrupt. */
const RUNNING_POLL_MS = 500;

// KernelPanel is the host's persistent Python/JavaScript kernel console: create, run a cell with its
// output and status, inspect names and types, restart (keeps workspace files) vs reset (wipes the
// workspace), interrupt exactly the running request - including the cell this panel runs, and saying
// when the runtime can only stop it by losing the kernel state - close, and the enforcement Core
// reports for each bound, so a supervised kill is never shown as a kernel guarantee.
export function KernelPanel({ sessionId, labels }: { sessionId: string; labels: AppCopy }) {
  const [kernels, setKernels] = useState<EvalKernel[]>();
  const [selected, setSelected] = useState("");
  const [language, setLanguage] = useState("python");
  const [code, setCode] = useState("x = 41\nprint(x)");
  const [result, setResult] = useState<EvalKernelResult>();
  const [inspection, setInspection] = useState<EvalKernelInspection>();
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // The cell this panel runs: the action that holds the panel while the interrupt stays available.
  const [running, setRunning] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const mounted = useRef(true);
  // The session the panel shows now: an answer for another session (the panel was re-pointed while the
  // call ran) is dropped, never shown as this session's.
  const shown = useRef(sessionId);
  shown.current = sessionId;
  const live = (session: string) => mounted.current && shown.current === session;
  const working = useRef(false);
  const interrupting = useRef(false);
  const current = kernels?.find(item => item.id === selected);

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  useEffect(() => {
    let closed = false;
    bridge.evalKernels(sessionId).then(value => {
      if (closed) return;
      setKernels(value);
      setSelected(id => value.some(item => item.id === id) ? id : value[0]?.id ?? "");
    }).catch(cause => { if (!closed) setError(String(cause)); });
    return () => { closed = true; };
  }, [sessionId, refresh]);
  useEffect(() => { setInspection(undefined); setResult(undefined); }, [selected]);
  useEffect(() => { setSelected(""); setNotice(""); setError(""); }, [sessionId]);
  // Core reports the request a cell runs as only on the kernel row; read it while the cell runs.
  useEffect(() => {
    if (!running) return;
    let closed = false;
    const timer = window.setInterval(() => {
      bridge.evalKernels(sessionId).then(value => { if (!closed) setKernels(value); }).catch(() => undefined);
    }, RUNNING_POLL_MS);
    return () => { closed = true; window.clearInterval(timer); };
  }, [running, sessionId]);

  const act = async (action: () => Promise<unknown>) => {
    if (working.current) return;
    working.current = true; setBusy(true);
    const session = sessionId;
    try { await action(); if (live(session)) { setError(""); setRefresh(n => n + 1); } }
    catch (cause) { if (live(session)) setError(String(cause)); }
    finally { working.current = false; if (mounted.current) setBusy(false); }
  };
  // The interrupt names the request Core reports as running, never "whatever runs now", and it is not
  // an act(): it has to reach the cell this panel's own run is waiting on.
	// The panel's own execute action refreshes when it returns; external requests need a refresh here.
	const interrupt = async (target: EvalKernel) => {
		if (!target.activeRequestId || interrupting.current) return;
		interrupting.current = true;
		try {
			const outcome = await bridge.interruptEvalKernel(sessionId, target.id, target.activeRequestId, target.generation);
			if (live(sessionId)) {
				setNotice(fill(labels.kernelInterruptDone, { status: outcome.status }));
				if (!running) setRefresh(n => n + 1);
			}
		} catch (cause) {
			if (live(sessionId)) setError(String(cause));
		} finally {
			interrupting.current = false;
		}
	};
  const kernel = typeof current?.enforcement?.memory === "string" ? current : undefined;
  // A runtime that cannot interrupt inside the kernel stops the cell by terminating the worker (L4).
  const interruptLosesState = kernel?.interrupt?.supported === false;

  return <section className="ri-evidence" aria-label={labels.programDebugKernel}>
    <div className="ri-debug-actions"><h3>{labels.programDebugKernel}</h3><Button size="sm" disabled={busy} onClick={() => setRefresh(n => n + 1)}>{labels.runtimeRefresh}</Button></div>
    <p>{labels.kernelHint}</p>
    {error && <p className="ri-error" role="alert">{error}</p>}
    {notice && <p className="ri-notice" role="status">{notice}</p>}
    <div className="ri-filters">
      <label>{labels.programDebugAdapter}<select value={language} onChange={e => setLanguage(e.target.value)}>
        <option value="python">{labels.kernelPython}</option>
        <option value="javascript">{labels.kernelJavaScript}</option>
      </select></label>
      <Button size="sm" disabled={busy} onClick={() => void act(async () => {
        const created = await bridge.createEvalKernel(sessionId, language);
        if (live(sessionId)) { setSelected(created.id); setNotice(`${labels.kernelCreate}: ${created.language}`); }
      })}>{labels.kernelCreate}</Button>
    </div>
    {!kernels?.length ? <p>{labels.kernelEmpty}</p> : <>
      <div className="ri-debug-actions">{kernels.map(item => <Button key={item.id} size="sm" aria-pressed={item.id === selected} onClick={() => setSelected(item.id)}>
        {item.language} · {item.state} · {labels.kernelGeneration} {item.generation}
      </Button>)}</div>
      {kernel && <>
        <dl className="ce-resources">
          <dt>{labels.kernelState}</dt><dd>{kernel.state} · {kernel.alive ? labels.kernelAlive : labels.kernelStopped}{kernel.lastError ? ` · ${kernel.lastError}` : ""}</dd>
          <dt>{labels.kernelGeneration}</dt><dd>{kernel.generation}{kernel.activeRequestId ? ` · ${labels.kernelRunning} ${kernel.activeRequestId}` : ""}</dd>
          {kernel.budget && <><dt>{labels.kernelBudget}</dt><dd>{labels.resourceWall} {kernel.budget.wallSeconds}s · CPU {kernel.budget.cpuSeconds}s · {labels.resourceMemory} {mib(kernel.budget.memoryBytes)} · {labels.resourceOutput} {mib(kernel.budget.outputBytes)} · {labels.resourceDisk} {mib(kernel.budget.diskBytes)} · {labels.kernelWorkers} {kernel.budget.maxWorkers}</dd></>}
          <dt>{labels.kernelEnforcement}</dt><dd>
            {labels.kernelEnforcementMemory} {kernel.enforcement.memory || labels.runtimeUnknown}
            {kernel.enforcement.memoryLimitBytes ? ` (${labels.kernelLimit} ${mib(kernel.enforcement.memoryLimitBytes)})` : ""}
            {kernel.enforcement.memoryRuntimeCapBytes ? ` · runtime ${mib(kernel.enforcement.memoryRuntimeCapBytes)}` : ""}
            {kernel.enforcement.memoryPollMs ? ` · ${labels.kernelPoll} ${kernel.enforcement.memoryPollMs}ms` : ""}
            {` · ${labels.kernelEnforcementCPU} ${kernel.enforcement.cpu || labels.runtimeUnknown} · ${labels.kernelEnforcementDisk} ${kernel.enforcement.disk || labels.runtimeUnknown}`}
          </dd>
        </dl>
        {!!kernel.enforcement.notes?.length && <details><summary>{labels.kernelEnforcementHint}</summary><ul>{kernel.enforcement.notes.map(note => <li key={note}>{note}</li>)}</ul></details>}
        <div className="ri-debug-actions">
          <Button size="sm" disabled={busy || !kernel.alive} onClick={() => void act(async () => {
            const next = await bridge.inspectEvalKernel(sessionId, kernel.id, [], 100);
            if (live(sessionId)) setInspection(next);
          })}>{labels.kernelInspect}</Button>
          <Button size="sm" disabled={(busy && !running) || !kernel.activeRequestId} onClick={() => void interrupt(kernel)}>
            {interruptLosesState ? labels.kernelInterruptLosesState : labels.kernelInterrupt}
          </Button>
          <Button size="sm" disabled={busy} onClick={() => void act(async () => {
            await bridge.restartEvalKernel(sessionId, kernel.id);
            if (live(sessionId)) setNotice(labels.kernelRestart);
          })}>{labels.kernelRestart}</Button>
          <Button size="sm" disabled={busy} onClick={() => void act(async () => {
            await bridge.resetEvalKernel(sessionId, kernel.id);
            if (live(sessionId)) setNotice(labels.kernelReset);
          })}>{labels.kernelReset}</Button>
          <Button size="sm" disabled={busy} onClick={() => void act(async () => {
            await bridge.closeEvalKernel(sessionId, kernel.id);
            if (live(sessionId)) setNotice(labels.kernelClose);
          })}>{labels.kernelClose}</Button>
        </div>
        {kernel.interrupt?.notes && <p className="tp-pane-muted">{kernel.interrupt.notes}</p>}
        {inspection && <details open><summary>{labels.kernelInspect}</summary>
          {!inspection.entries.length ? <p>{labels.kernelInspectEmpty}</p> : <dl className="ce-resources">
            {inspection.entries.map(entry => <div key={`${entry.name}:${entry.type}`}><dt>{entry.name}</dt><dd>{entry.type}</dd></div>)}
          </dl>}
          {inspection.truncated && <p role="status">{labels.programDebugTruncated}</p>}
        </details>}
        <form className="ri-filters" onSubmit={e => { e.preventDefault(); void act(async () => {
          setRunning(true);
          try {
            const next = await bridge.executeEvalKernel(sessionId, kernel.id, code, [], kernel.generation);
            if (live(sessionId)) { setResult(next); setInspection(undefined); }
          } finally {
            if (mounted.current) setRunning(false);
          }
        }); }}>
          <label>{labels.kernelCode}<textarea value={code} rows={5} maxLength={65536} onChange={e => setCode(e.target.value)} /></label>
          <Button size="sm" type="submit" disabled={busy || !kernel.alive || !code}>{labels.kernelRun}</Button>
        </form>
        {busy && <p role="status">{labels.kernelRunning}</p>}
        {result && <div className="pd-stop" aria-label={labels.kernelOutput}>
          <h4>{labels.kernelStatus}: <code>{result.status}</code> · {result.stateStatus}{result.limit ? ` · ${labels.kernelLimitFired}: ${result.limit} (${result.enforcement || labels.runtimeUnknown})` : ""}</h4>
          {result.lost && <p className="ri-error" role="alert">{labels.kernelLostResult}</p>}
          <pre>{result.stdout || labels.kernelNoOutput}</pre>
          {result.stderr && <pre className="ri-error">{result.stderr}</pre>}
          {result.error && <pre className="ri-error">{result.error}{result.traceback ? `\n${result.traceback}` : ""}</pre>}
          <p className="tp-pane-muted">{result.durationMs}ms · CPU {result.usage.cpuMs}ms · {labels.resourceMemory} {mib(result.usage.memoryPeakBytes)} · {labels.resourceOutput} {result.usage.outputBytes} B</p>
        </div>}
      </>}
    </>}
  </section>;
}

function mib(bytes: number | undefined): string {
  return bytes ? `${(bytes / 1048576).toFixed(2)} MiB` : "—";
}
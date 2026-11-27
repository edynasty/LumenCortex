import { useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type {
  ProgramDebugControl, ProgramDebugEvaluation, ProgramDebugFrame, ProgramDebugGrant, ProgramDebugState,
  ProgramDebugStop, ProgramDebugView,
} from "../../lib/program-debug-types";
import { Button } from "../primitives/Button";
import "./program-debug.css";

// ProgramDebugPanel is the host's direct debugger: adapters with their discovery status, the
// session grant, a launch/attach form, verified breakpoints, adapter exception filters, control
// calls that wait for the stop (showing its reason, frames and exception), bounded stack/scopes/
// variables with stale-reference refresh, evaluation with the distinct not-granted refusal, and a
// stop that reports the cleanup Core ran.
export function ProgramDebugPanel({ sessionId, labels }: { sessionId: string; labels: AppCopy }) {
  const [state, setState] = useState<ProgramDebugState>();
  const [selected, setSelected] = useState("");
  const [adapter, setAdapter] = useState("");
  const [program, setProgram] = useState("");
  const [args, setArgs] = useState("[]");
  const [prepare, setPrepare] = useState(false);
  const [source, setSource] = useState("");
  const [line, setLine] = useState(1);
  const [condition, setCondition] = useState("");
  const [verified, setVerified] = useState<{ line: number; verified: boolean; message?: string }[]>([]);
  const [threads, setThreads] = useState<NonNullable<ProgramDebugView["threads"]>>([]);
  const [frames, setFrames] = useState<ProgramDebugFrame[]>([]);
  const [scopes, setScopes] = useState<NonNullable<ProgramDebugView["scopes"]>>([]);
  const [variables, setVariables] = useState<NonNullable<ProgramDebugView["variables"]>>([]);
  const [thread, setThread] = useState(0);
  const [frame, setFrame] = useState<number>();
  const [expression, setExpression] = useState("");
  const [sideEffects, setSideEffects] = useState(false);
  const [value, setValue] = useState("");
  const [notGranted, setNotGranted] = useState(false);
  const [stale, setStale] = useState(false);
  const [truncated, setTruncated] = useState(false);
  const [stop, setStop] = useState<ProgramDebugStop>();
  const [cleanup, setCleanup] = useState("");
  const [waitSeconds, setWaitSeconds] = useState(10);
  const [asyncWait, setAsyncWait] = useState(false);
  const [filters, setFilters] = useState<string[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const mounted = useRef(true);
  const working = useRef(false);
  const serial = useRef(0);
  const inspection = useRef(0);
  const current = state?.sessions?.find(item => item.id === selected);
  const control: ProgramDebugControl | undefined = current && { sessionId, debugId: current.id, epoch: current.epoch, threadId: thread || current.threadId };
  const paused = current?.state === "stopped";
  const owned = current?.owner === "human";
  const lost = current?.state === "lost" || current?.state === "cleanup_failed";

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; serial.current++; inspection.current++; };
  }, []);
  useEffect(() => {
    let closed = false; let reading = false; let failed = false;
    const load = async () => {
      if (closed || reading || failed || working.current) return;
      reading = true; const version = serial.current;
      try {
        const next = await bridge.programDebugState(sessionId);
        if (!closed && version === serial.current) {
          setState(next); setError("");
          setAdapter(id => id || next.adapters?.find(item => item.available)?.id || next.adapters?.[0]?.id || "");
          setSelected(id => next.sessions?.some(item => item.id === id) ? id : next.sessions?.[0]?.id || "");
        }
      } catch (cause) { if (!closed && version === serial.current) { failed = true; setError(String(cause)); } }
      finally { reading = false; }
    };
    void load(); const timer = window.setInterval(() => void load(), 500);
    return () => { closed = true; window.clearInterval(timer); };
  }, [sessionId, refresh]);
  useEffect(() => {
    inspection.current++; setThreads([]); setFrames([]); setScopes([]); setVariables([]); setThread(0); setFrame(undefined); setValue(""); setTruncated(false); setStale(false); setNotGranted(false);
  }, [selected, paused, current?.epoch]);
  // Filters are the adapter's: a replaced component reads them from the session snapshot.
  useEffect(() => { setFilters(current?.exceptionFilters ? [...current.exceptionFilters] : []); }, [current?.id, current?.exceptionFilters]);

  const act = async (action: () => Promise<unknown>) => {
    if (working.current) return;
    working.current = true; serial.current++; inspection.current++; setBusy(true);
    try { await action(); if (mounted.current) { setError(""); setRefresh(n => n + 1); } }
    catch (cause) { if (mounted.current) setError(String(cause)); }
    finally { working.current = false; if (mounted.current) setBusy(false); }
  };
  const grant = (field: keyof ProgramDebugGrant, enabled: boolean) => {
    if (!state) return;
    void act(() => bridge.programDebugGrant(sessionId, { ...state.grant, [field]: enabled }));
  };
  const inspect = async (kind: string, reference: number) => {
    if (!control || !paused || !owned || working.current) return;
    const version = ++inspection.current;
    try {
      const result = await bridge.programDebugInspect(control, kind, reference);
      if (!mounted.current || version !== inspection.current) return;
      setTruncated(result.truncated); setError("");
      if (result.stale) { setStale(true); setScopes([]); setVariables([]); setFrame(undefined); setValue(""); setThreads([]); setFrames([]); return; }
      if (kind === "threads") setThreads(result.threads ?? []);
      if (kind === "stackTrace") { setThread(reference); setFrames(result.stackFrames ?? []); setScopes([]); setVariables([]); setFrame(undefined); }
      if (kind === "scopes") { setFrame(reference); setScopes(result.scopes ?? []); setVariables([]); }
      if (kind === "variables") setVariables(result.variables ?? []);
    } catch (cause) { if (mounted.current && version === inspection.current) setError(String(cause)); }
  };
  const command = (action: string) => {
    if (!control) return;
    inspection.current++; setThreads([]); setFrames([]); setScopes([]); setVariables([]); setFrame(undefined); setValue(""); setCleanup(""); setNotGranted(false);
    void act(async () => {
      const result = await bridge.programDebugControlWait({ ...control, action }, waitSeconds, asyncWait);
      if (mounted.current) { setStop(result); setSelected(result.session.id); }
    });
  };
  const evaluate = (result: ProgramDebugEvaluation) => {
    if (result.notGranted) { setNotGranted(true); setValue(""); return; }
    setNotGranted(false);
    if (result.stale) { setStale(true); setValue(""); return; }
    setStale(false); setValue(result.value);
  };

  const adapters = state?.adapters ?? [];
  const chosen = adapters.find(item => item.id === adapter);
  const noAdapters = !adapters.length;

  return <section className="pd-panel" aria-label={labels.programDebugger}>
    <div className="ri-debug-actions"><h3>{labels.programDebugger}</h3><Button size="sm" disabled={busy} onClick={() => setRefresh(n => n + 1)}>{labels.runtimeRefresh}</Button></div>
    <p>{labels.programDebugHint}</p>
    {error && <p className="ri-error" role="alert">{error}</p>}
    {noAdapters ? <p>{labels.programDebugUnavailable}</p> : <>
      <ul className="pd-adapters" aria-label={labels.programDebugAdapter}>
        {adapters.map(item => <li key={item.id} aria-pressed={item.id === adapter}>
          <button type="button" className="pd-row" disabled={!item.available} onClick={() => setAdapter(item.id)}>
            <strong>{item.id}</strong> <span>{item.language}</span>
            <small>{item.available ? labels.programDebugAdapterAvailable : labels.programDebugAdapterUnavailable}{item.version ? ` · ${item.version}` : ""}</small>
          </button>
          {!item.available && item.reason ? <p className="tp-pane-muted">{labels.programDebugAdapterReason}: {item.reason}</p> : null}
        </li>)}
      </ul>
      <div className="pd-grants">{([["enabled", labels.programDebugEnable], ["allowAttach", labels.programDebugAttachGrant], ["allowEvaluate", labels.programDebugEvaluateGrant]] as const).map(([field, text]) => <label key={field}><input type="checkbox" checked={state!.grant[field]} disabled={busy} onChange={e => grant(field, e.target.checked)} />{text}</label>)}</div>
      <form className="ri-filters" onSubmit={e => { e.preventDefault(); void act(async () => {
        const parsed: unknown = JSON.parse(args);
        if (!Array.isArray(parsed) || parsed.some(item => typeof item !== "string")) throw new Error(labels.programDebugArgs);
        const next = await bridge.programDebugStart({ sessionId, adapterId: adapter, program, args: parsed, prepareForAttach: prepare });
        if (mounted.current) setSelected(next.id);
      }); }}>
        <label>{labels.programDebugProgram}<input value={program} maxLength={4096} required onChange={e => setProgram(e.target.value)} /></label>
        <label>{labels.programDebugArgs}<input value={args} maxLength={16384} onChange={e => setArgs(e.target.value)} /></label>
        <label className="pd-check"><input type="checkbox" checked={prepare} disabled={!state!.grant.allowAttach} onChange={e => setPrepare(e.target.checked)} />{labels.programDebugPrepare}</label>
        <Button size="sm" type="submit" disabled={busy || !state!.grant.enabled || !program || !chosen?.available || (prepare && !state!.grant.allowAttach)}>{labels.programDebugStart}</Button>
      </form>
    </>}
    {!state?.sessions?.length ? <p>{labels.programDebugEmpty}</p> : <>
      <div className="pd-sessions">{state.sessions.map(item => <Button key={item.id} size="sm" aria-pressed={item.id === selected} onClick={() => setSelected(item.id)}>{item.adapterId} · {item.state} · {item.id.slice(0, 8)}</Button>)}</div>
      {current && control && <>
        <div className="ri-debug-actions">
          <code>{current.state} / {current.owner}</code>
          {lost && <strong className="ri-error">{labels.programDebugLost}{current.error ? `: ${current.error}` : ""}</strong>}
          <Button size="sm" disabled={busy || !owned || current.state !== "prepared" || !state!.grant.allowAttach} onClick={() => void act(() => bridge.programDebugAttach(control))}>{labels.programDebugAttach}</Button>
          <Button size="sm" disabled={busy || !owned || current.state !== "configuring"} onClick={() => command("configure")}>{labels.programDebugConfigure}</Button>
          <Button size="sm" disabled={busy || !owned || !paused} onClick={() => command("continue")}>{labels.agentDebugContinue}</Button>
          <Button size="sm" disabled={busy || !owned || current.state !== "running"} onClick={() => command("pause")}>{labels.agentDebugPause}</Button>
          {([["step_over", labels.programDebugStepOver], ["step_into", labels.programDebugStepInto], ["step_out", labels.programDebugStepOut]] as const).map(([action, text]) => <Button key={action} size="sm" disabled={busy || !owned || !paused} onClick={() => command(action)}>{text}</Button>)}
          <Button size="sm" disabled={busy} onClick={() => void act(() => bridge.programDebugTakeover(control, owned ? "agent" : "human"))}>{owned ? labels.programDebugHandback : labels.programDebugTakeover}</Button>
          <Button size="sm" disabled={busy} onClick={() => void act(async () => {
            const result = await bridge.programDebugStop(control, true);
            if (mounted.current) { setCleanup(result.cleanup); setStop({ session: result.session, stop: { reason: "terminated", state: result.session.state, topFrames: [] } }); }
          })}>{labels.programDebugStop}</Button>
        </div>
        <div className="ri-filters">
          <label>{labels.programDebugWait}<input type="number" min={0} max={30} value={waitSeconds} onChange={e => setWaitSeconds(Math.max(0, Math.min(30, e.target.valueAsNumber || 0)))} /></label>
          <label className="pd-check"><input type="checkbox" checked={asyncWait} onChange={e => setAsyncWait(e.target.checked)} />{labels.programDebugAsync}</label>
        </div>
        {stop && <div className="pd-stop" role="status">
          <h4>{labels.programDebugStopInfo}: <code>{stop.stop.reason}</code> {stop.stop.state ? `· ${stop.stop.state}` : ""}</h4>
          {!!stop.stop.topFrames?.length && <ul>{stop.stop.topFrames.map(item => <li key={item.id}><strong>{item.name}</strong> <code>{item.path ?? ""}:{item.line}</code></li>)}</ul>}
          {stop.stop.exception && <p>{labels.programDebugException}: <code>{stop.stop.exception.id || stop.stop.exception.description || stop.stop.exception.message || ""}</code></p>}
          {cleanup && <p>{labels.programDebugCleanup}: <code>{cleanup}</code></p>}
        </div>}
        <form className="ri-filters" onSubmit={e => { e.preventDefault(); void act(async () => {
          const result = await bridge.programDebugBreakpoints(control, source, [{ line, condition }]);
          if (mounted.current) setVerified(result.breakpoints.map(item => ({ line: item.line, verified: item.verified, message: item.message })));
        }); }}>
          <label>{labels.programDebugSource}<input value={source} maxLength={4096} required onChange={e => setSource(e.target.value)} /></label>
          <label>{labels.programDebugLine}<input type="number" min={1} value={line} required onChange={e => setLine(e.target.valueAsNumber)} /></label>
          <label>{labels.programDebugCondition}<input value={condition} maxLength={1024} disabled={!state!.grant.allowEvaluate} onChange={e => setCondition(e.target.value)} /></label>
          <Button size="sm" type="submit" disabled={busy || !owned || !source || current.state === "prepared"}>{labels.programDebugBreakpoint}</Button>
          <Button size="sm" disabled={busy || !owned || !source} onClick={() => void act(async () => {
            const result = await bridge.programDebugBreakpoints(control, source, []);
            if (mounted.current) setVerified(result.breakpoints.map(item => ({ line: item.line, verified: item.verified, message: item.message })));
          })}>{labels.programDebugClear}</Button>
        </form>
        {!!verified.length && <ul className="pd-breakpoints" aria-label={labels.programDebugBreakpoint}>{verified.map(item => <li key={`${item.line}:${item.message ?? ""}`}>
          <code>{item.line}</code>
          <span>{item.verified ? labels.programDebugBreakpointVerified : labels.programDebugBreakpointUnverified}</span>
          {item.message ? <small>{item.message}</small> : null}
        </li>)}</ul>}
        {!!current.exceptionFilters?.length && <fieldset className="pd-filters">
          <legend>{labels.programDebugExceptionFilters}</legend>
          {current.exceptionFilters.map(filter => <label key={filter} className="pd-check">
            <input type="checkbox" checked={filters.includes(filter)} disabled={busy || !owned}
              onChange={e => void act(async () => {
                const next = e.target.checked ? [...filters, filter] : filters.filter(item => item !== filter);
                await bridge.programDebugExceptionFilters(control, next);
                if (mounted.current) setFilters(next);
              })} />{filter}
          </label>)}
        </fieldset>}
        <p>{labels.programDebugPausedHint}</p>
        {stale && <p className="ri-notice" role="status">{labels.programDebugStale}</p>}
        <div className="pd-inspection">
          <section><h4>{labels.programDebugThreads}</h4><Button size="sm" disabled={!paused || !owned || busy} onClick={() => void inspect("threads", 0)}>{labels.runtimeRefresh}</Button>
            {threads.map(item => <button className="pd-row" key={item.id} aria-pressed={thread === item.id} onClick={() => void inspect("stackTrace", item.id)}>{item.name} <code>{item.id}</code></button>)}
          </section>
          <section><h4>{labels.programDebugStack}</h4>{frames.map(item => <button className="pd-row" key={item.id} aria-pressed={frame === item.id} onClick={() => { setSource(item.source.path ?? ""); setLine(item.line); void inspect("scopes", item.id); }}><strong>{item.name}</strong><code>{item.source.path ?? item.source.name}:{item.line}</code></button>)}</section>
          <section><h4>{labels.programDebugVariables}</h4><div className="ri-debug-actions">{scopes.map(item => <Button key={item.variablesReference} size="sm" onClick={() => void inspect("variables", item.variablesReference)}>{item.name}</Button>)}</div>
            <dl>{variables.map((item, index) => <div key={`${item.name}:${index}`}><dt>{item.name} <small>{item.type}</small></dt><dd><code>{item.value}</code>{item.variablesReference > 0 && <Button size="sm" onClick={() => void inspect("variables", item.variablesReference)}>{labels.programDebugInspect}</Button>}</dd></div>)}</dl>
          </section>
        </div>
        {truncated && <p role="status">{labels.programDebugTruncated}</p>}
        <form className="ri-filters" onSubmit={e => { e.preventDefault(); if (frame !== undefined) void act(async () => {
          const result = await bridge.programDebugEvaluate(control, frame, expression, sideEffects);
          if (mounted.current) evaluate(result);
        }); }}>
          <label>{labels.programDebugWatch}<input value={expression} maxLength={1024} onChange={e => setExpression(e.target.value)} /></label>
          <label className="pd-check"><input type="checkbox" checked={sideEffects} disabled={!state!.grant.allowEvaluate} onChange={e => setSideEffects(e.target.checked)} />{labels.programDebugEvaluateGrant}</label>
          <Button size="sm" type="submit" disabled={busy || !paused || !owned || frame === undefined || !expression || (sideEffects && !state!.grant.allowEvaluate)}>{labels.programDebugInspect}</Button>
        </form>
        {notGranted && <p className="ri-notice" role="status">{labels.programDebugNotGranted}</p>}
        {value && <pre className="pd-value">{value}</pre>}
      </>}
    </>}
  </section>;
}

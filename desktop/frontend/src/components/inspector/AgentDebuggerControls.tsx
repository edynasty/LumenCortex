import { useCallback, useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { AgentDebugBreakpoint, AgentDebugSnapshot } from "../../types";
import { Button } from "../primitives/Button";

const boundaries = ["BeforeModelCall", "AfterModelCall", "BeforeToolCall", "AfterToolCall", "ToolFailure", "PermissionDenied", "BeforeSubagentStart", "AfterSubagentEnd", "WorkflowTransition", "BeforeDelivery"];

export function AgentDebuggerControls({ sessionId, labels }: { sessionId: string; labels: AppCopy }) {
  const [snapshot, setSnapshot] = useState<AgentDebugSnapshot>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const [event, setEvent] = useState(boundaries[0]);
  const [tool, setTool] = useState("");
  const [agent, setAgent] = useState("");
  const [conditions, setConditions] = useState("{}");
  const [once, setOnce] = useState(false);
  useEffect(() => {
    let disposed = false; let reading = false; let failed = false;
    const read = async () => {
      if (reading || failed) return;
      reading = true;
      try { const value = await bridge.agentDebugSnapshot(sessionId); if (!disposed) { setSnapshot(current => current?.runId === value.runId && current.revision > value.revision ? current : value); setError(""); } }
      catch (cause) { failed = true; if (!disposed) setError(String(cause)); }
      finally { reading = false; }
    };
    setSnapshot(undefined); setError(""); void read();
    const timer = window.setInterval(() => { void read(); }, 500);
    return () => { disposed = true; window.clearInterval(timer); };
  }, [sessionId, revision]);
  const command = useCallback(async (action: string, breakpoints?: AgentDebugBreakpoint[]) => {
    if (!snapshot || busy) return;
    setBusy(true);
    try { setSnapshot(await bridge.controlAgentDebug({ sessionId, runId: snapshot.runId, revision: snapshot.revision, action, breakpoints })); setError(""); }
    catch (cause) { setError(String(cause)); }
    finally { setBusy(false); }
  }, [snapshot, busy, sessionId]);
  const paused = snapshot?.state === "paused";
  const active = Boolean(snapshot && !["inactive", "closed"].includes(snapshot.state));
  return <section className="ri-debugger" aria-label={labels.agentDebugger}>
    <div className="ri-debug-actions"><h3>{labels.agentDebugger}</h3><code>{snapshot?.state ?? labels.runtimeLoading} {snapshot?.boundary?.event}</code>
      <Button size="sm" disabled={busy || !active || paused || Boolean(error)} onClick={() => void command("pause")}>{labels.agentDebugPause}</Button>
      {([ ["continue", labels.agentDebugContinue], ["step_agent", labels.agentDebugStepAgent], ["step_model", labels.agentDebugStepModel], ["step_tool", labels.agentDebugStepTool], ["step_turn", labels.agentDebugStepTurn] ] as const).map(([action, text]) => <Button key={action} size="sm" disabled={busy || !paused || Boolean(error)} onClick={() => void command(action)}>{text}</Button>)}
      <Button size="sm" disabled={busy || !active} onClick={() => void command("cancel")}>{labels.agentDebugCancel}</Button>
      <Button size="sm" onClick={() => setRevision(value => value + 1)}>{labels.runtimeRefresh}</Button>
    </div>
    {error && <p className="ri-error" role="alert">{error}</p>}
    <p>{labels.agentDebugHint}</p>
    <details><summary>{labels.agentDebugBreakpoints} ({snapshot?.breakpoints?.length ?? 0})</summary>
      <ul>{snapshot?.breakpoints?.map(item => <li key={item.id}><label><input type="checkbox" checked={item.enabled} disabled={busy || !active} onChange={e => void command("breakpoints", snapshot.breakpoints.map(b => b.id === item.id ? { ...b, enabled: e.target.checked } : b))} />{item.event} {item.tool} {item.once ? labels.agentDebugOnce : ""}</label><Button size="sm" disabled={busy || !active} onClick={() => void command("breakpoints", snapshot.breakpoints.filter(b => b.id !== item.id))}>{labels.notebookDelete}</Button></li>)}</ul>
      <form className="ri-filters" onSubmit={e => { e.preventDefault(); try {
        const parsed: unknown = JSON.parse(conditions);
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed) || Object.values(parsed).some(value => typeof value !== "string")) throw new Error(labels.agentDebugCondition);
        void command("breakpoints", [...(snapshot?.breakpoints ?? []), { id: crypto.randomUUID(), event, enabled: true, once, tool, agent, conditions: parsed as Record<string, string> }]);
      } catch (cause) { setError(String(cause)); } }}>
        <label>{labels.runtimeType}<select value={event} onChange={e => setEvent(e.target.value)}>{boundaries.map(value => <option key={value}>{value}</option>)}</select></label>
        <label>{labels.agentDebugTool}<input value={tool} maxLength={128} onChange={e => setTool(e.target.value)} /></label>
        <label>{labels.agentDebugAgent}<input value={agent} maxLength={128} onChange={e => setAgent(e.target.value)} /></label>
        <label>{labels.agentDebugCondition}<input value={conditions} maxLength={1024} onChange={e => setConditions(e.target.value)} /></label>
        <label><input type="checkbox" checked={once} onChange={e => setOnce(e.target.checked)} />{labels.agentDebugOnce}</label>
        <Button size="sm" type="submit" disabled={busy || !active || (snapshot?.breakpoints?.length ?? 0) >= 64}>{labels.agentDebugAdd}</Button>
      </form>
    </details>
  </section>;
}

import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ExecutionResource } from "../../lib/context-evidence-types";
import type { ProcessInfo } from "../../lib/eval-kernel-types";
import { Button } from "../primitives/Button";
import "./runtime-inspector.css";

/**
 * Core's resource view of the session's kernels and its census of managed processes. A new `refreshKey`
 * re-reads both: the Notebook view passes its kernels, which it reloads after every run, reset and close,
 * so the usage and the process rows follow the cells. A re-read keeps what is shown until Core answers;
 * clearing first would collapse the section and move the page under the reader on every run.
 */
export function ResourceInspector({ sessionId, labels, refreshKey }: { sessionId: string; labels: AppCopy; refreshKey?: unknown }) {
  const [resources, setResources] = useState<ExecutionResource[]>();
  const [processes, setProcesses] = useState<ProcessInfo[]>();
  const [error, setError] = useState("");
  const [censusError, setCensusError] = useState("");
  const [loading, setLoading] = useState(true);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    let disposed = false;
    setLoading(true);
    bridge.executionResources(sessionId).then(value => { if (!disposed) { setResources(value); setError(""); } })
      .catch(cause => { if (!disposed) { setResources(undefined); setError(String(cause)); } });
    // Core's census is per host process: a Linux UID broker reports none, and that is shown as empty.
    // The probe is optional in a host that predates the census, so a missing binding reads as empty; a
    // refused read (a daemon that withholds the census) is shown as refused, never as "no processes".
    (bridge.processCensus?.(sessionId) ?? Promise.resolve([])).then(value => { if (!disposed) { setProcesses(value); setCensusError(""); } })
      .catch(cause => { if (!disposed) { setProcesses(undefined); setCensusError(String(cause)); } })
      .finally(() => { if (!disposed) setLoading(false); });
    return () => { disposed = true; };
  }, [sessionId, refresh, refreshKey]);
  const mib = (bytes: number | undefined) => bytes ? `${(bytes / 1048576).toFixed(2)} MiB` : labels.runtimeUnknown;
  return <section className="ri-evidence" aria-label={labels.resourceInspector}>
    <div className="ri-debug-actions"><h3>{labels.resourceInspector}</h3><Button size="sm" disabled={loading} onClick={() => setRefresh(n => n + 1)}>{labels.runtimeRefresh}</Button></div>
    <p>{labels.resourceHint}</p>
    {loading && resources === undefined && !error && <p role="status">{labels.runtimeLoading}</p>}
    {error && <p className="ri-error" role="alert">{labels.runtimeUnavailable}: {error}</p>}
    {resources?.length === 0 && <p>{labels.resourceEmpty}</p>}
    {resources?.map(item => <details key={item.kernel.sessionId} open>
      <summary>{item.kernel.language} · {item.health.state} · {item.health.generation}</summary>
      <dl className="ce-resources">
        <dt>{labels.runtimeSession}</dt><dd>{item.kernel.sessionId}</dd>
        <dt>{labels.resourceHealth}</dt><dd>{item.health.workerAlive ? labels.resourceAlive : labels.resourceStopped} · {new Date(item.health.checkedAt).toLocaleTimeString()}</dd>
        {item.limits && <><dt>{labels.resourceLimits}</dt><dd>{labels.resourceMemory} {mib(item.limits.memoryBytes)} ({item.limits.memoryEnforcement}) · CPU {item.limits.cpuSeconds}s ({item.limits.cpuEnforcement}) · {labels.resourceWall} {item.limits.wallSeconds}s · {labels.resourceOutput} {mib(item.limits.outputBytes)} · {labels.resourceDisk} {mib(item.limits.diskBytes)} ({item.limits.diskEnforcement})</dd></>}
        <dt>{labels.resourceUsage}</dt><dd>{item.lastUsage ? `${labels.resourceWall} ${item.lastUsage.wallMs}ms · CPU ${item.lastUsage.cpuMs}ms · ${labels.resourceMemory} ${mib(item.lastUsage.memoryPeakBytes)} · ${labels.resourceOutput} ${item.lastUsage.outputBytes} B · ${labels.resourceArtifact} ${item.lastUsage.artifactBytes} B` : labels.runtimeUnknown}</dd>
      </dl>
      {!!item.limits?.notes?.length && <details><summary>{labels.resourceEnforcement}</summary><ul>{item.limits.notes.map(note => <li key={note}>{note}</li>)}</ul></details>}
      {item.health.lastError && <p role="alert">{item.health.lastError}</p>}
    </details>)}
    <details open>
      <summary>{labels.resourceProcesses} <span className="tp-pane-count">{processes?.length ?? ""}</span></summary>
      {censusError ? <p className="ri-error" role="alert">{labels.runtimeUnavailable}: {censusError}</p> : !processes?.length ? <p>{labels.resourceProcessesEmpty}</p> : <ul className="ri-processes">
        {processes.map(row => <li key={`${row.pid}:${row.state}`}>
          <code>#{row.pid} {row.owner.component || row.owner.objectId || ""}</code>
          <span>{row.state}{row.owner.runId ? ` · ${row.owner.runId.slice(0, 8)}` : ""}</span>
          <small>{labels.kernelEnforcementMemory} {row.memoryEnforcement}{row.memoryLimitBytes ? ` (${mib(row.memoryLimitBytes)})` : ""}
            {row.memoryPollMs ? ` · ${labels.kernelPoll} ${row.memoryPollMs}ms` : ""}
            {` · CPU ${row.cpuEnforcement} · ${labels.kernelEnforcementDisk} ${row.diskEnforcement}`}
            {row.rssBytes ? ` · RSS ${mib(row.rssBytes)}` : ""}</small>
        </li>)}
      </ul>}
    </details>
  </section>;
}

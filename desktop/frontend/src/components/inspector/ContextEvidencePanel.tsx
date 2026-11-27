import { useEffect, useState } from "react";
import { bridge } from "../../lib/bridge";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { ContextGraphView } from "../../lib/context-evidence-types";
import { Button } from "../primitives/Button";

export function ContextEvidencePanel({ sessionId, labels }: { sessionId: string; labels: AppCopy }) {
  const [graph, setGraph] = useState<ContextGraphView>();
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [refresh, setRefresh] = useState(0);
  const [page, setPage] = useState(0);
  useEffect(() => {
    let disposed = false;
    setGraph(undefined); setError(""); setLoading(true); setPage(0);
    bridge.contextGraph(sessionId).then(value => { if (!disposed) setGraph(value); })
      .catch(cause => { if (!disposed) setError(String(cause)); })
      .finally(() => { if (!disposed) setLoading(false); });
    return () => { disposed = true; };
  }, [sessionId, refresh]);
  const visible = graph?.nodes.slice(page * 24, (page + 1) * 24) ?? [];
  return <section className="ri-evidence" aria-label={labels.contextEvidence}>
    <div className="ri-debug-actions"><h3>{labels.contextEvidence}</h3><Button size="sm" disabled={loading} onClick={() => setRefresh(n => n + 1)}>{labels.runtimeRefresh}</Button></div>
    <p>{labels.contextEvidenceHint}</p>
    {loading && <p role="status">{labels.runtimeLoading}</p>}
    {error && <p className="ri-error" role="alert">{labels.runtimeUnavailable}: {error}</p>}
    {graph && <>
      {(graph.truncated || graph.prunedThrough > 0) && <p>{labels.runtimeBounded}</p>}
      <p>{labels.contextCandidatesRejected}: {graph.rejectedCandidates} · v{graph.stateVersion} · <time dateTime={graph.capturedAt}>{new Date(graph.capturedAt).toLocaleTimeString()}</time></p>
      <h4>{labels.contextAttention}</h4>
      {!graph.attention.length && <p>{labels.contextAttentionEmpty}</p>}
      <ol className="ce-attention">{graph.attention.map(item => <li key={item.nodeId}>
        <strong>{item.summary}</strong><span>{item.reason} · {item.validation} · {item.freshness}</span><code>{item.sourceRef}</code>
      </li>)}</ol>
      <details><summary>{labels.contextSources} ({graph.nodes.length})</summary>
        <ul className="ce-nodes">{visible.map(node => <li key={node.id}>
          <strong>{node.kind} · {node.summary || node.id}</strong>
          <span>{node.status} · {node.validation} · {node.freshness}</span><code>{node.sourceRef}</code>
          {graph.links.filter(link => link.to === node.id).map(link => <span key={`${link.from}:${link.kind}:${link.to}`}>{link.from} → {link.kind} → {link.to}</span>)}
        </li>)}</ul>
        <div className="ri-debug-actions">
          <Button size="sm" disabled={page === 0} onClick={() => setPage(n => n - 1)}>{labels.contextPrevious}</Button>
          <span>{graph.nodes.length ? page * 24 + 1 : 0}–{Math.min((page + 1) * 24, graph.nodes.length)} / {graph.nodes.length}</span>
          <Button size="sm" disabled={(page + 1) * 24 >= graph.nodes.length} onClick={() => setPage(n => n + 1)}>{labels.runtimeMore}</Button>
        </div>
      </details>
    </>}
  </section>;
}

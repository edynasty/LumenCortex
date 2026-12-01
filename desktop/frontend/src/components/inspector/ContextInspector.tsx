/*
 * The Inspector's Context page body (DT-02b, COGNITIVE_WORKSPACE_DESIGN.md §5): Core's context graph for
 * the session (GetContextGraph), read-only. Attention first, a counterexample or a stale check on top,
 * then the nodes in groups. A refresh keeps the last snapshot on screen; the page says when the run has
 * moved past it, when Core's projection raced a change, and when this Core has no context graph at all.
 */
import { useCallback, useEffect, useRef, useState } from "react";
import { bridge } from "../../lib/bridge";
import { contextTone, contextWord, graphBehind, graphRaced, groupNodes, type ContextGroup } from "../../lib/context-inspector";
import type { ContextGraphView, ContextNode } from "../../lib/context-evidence-types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import type { RuntimeEvent } from "../../types";
import { RegionErrorBanner } from "../primitives/ContributionBoundary";
import { Icon } from "../primitives/Icon";
import { IconButton } from "../primitives/IconButton";
import { InspectorSection } from "./Section";

const GROUP_SHOWN = 8;
const GROUPS: { id: ContextGroup; title: keyof AppCopy }[] = [
  { id: "experience", title: "ctxGroupExperience" },
  { id: "sources", title: "ctxGroupSources" },
  { id: "execution", title: "ctxGroupExecution" },
  { id: "other", title: "ctxGroupOther" },
];

/** Core's word in the user's language; one this build does not know stays as Core wrote it. */
function Word({ value, labels }: { value: string; labels: AppCopy }) {
  if (!value) return null;
  const known = contextWord(value, labels);
  return known ? <span className="ctx-word">{known}</span> : <code className="ctx-word is-raw">{value}</code>;
}

function NodeRow({ node, labels }: { node: ContextNode; labels: AppCopy }) {
  const tone = contextTone("", node.freshness);
  return (
    <li className={`ctx-node tone-${tone}`}>
      <span className="ctx-node-summary" title={node.summary || node.id}>{node.summary || node.id}</span>
      <span className="ctx-node-meta">
        {node.status && <code className="ctx-word is-raw">{node.status}</code>}
        <Word value={node.validation} labels={labels} />
        <Word value={node.freshness} labels={labels} />
      </span>
      <code className="ctx-node-ref" title={node.sourceRef}>{node.sourceRef}</code>
    </li>
  );
}

function Group({ title, nodes, labels }: { title: string; nodes: ContextNode[]; labels: AppCopy }) {
  const [all, setAll] = useState(false);
  if (nodes.length === 0) return null;
  const shown = all ? nodes : nodes.slice(0, GROUP_SHOWN);
  return (
    <InspectorSection
      title={title}
      badge={<span className="tp-pane-count">{nodes.length}</span>}
      action={nodes.length > GROUP_SHOWN && (
        <button type="button" className="link-btn" onClick={() => setAll(!all)}>
          {all ? labels.ctxShowFewer : labels.ctxShowAll.replace("{count}", String(nodes.length))}
        </button>
      )}
    >
      <ol className="ctx-nodes">{shown.map((node) => <NodeRow key={node.id} node={node} labels={labels} />)}</ol>
    </InspectorSection>
  );
}

export function ContextInspector({ sessionId, events, labels }: { sessionId: string; events: RuntimeEvent[]; labels: AppCopy }) {
  const [graph, setGraph] = useState<ContextGraphView>();
  const [error, setError] = useState<unknown>();
  const [loading, setLoading] = useState(true);
  const current = useRef(sessionId);
  current.current = sessionId;

  const load = useCallback(() => {
    setLoading(true);
    bridge.contextGraph(sessionId).then(
      (value) => { if (current.current === sessionId) { setGraph(value); setError(undefined); } },
      (cause) => {
        if (current.current !== sessionId) return;
        console.warn("GetContextGraph failed", cause); // the page shows the class, never the raw text
        setError(cause ?? "error");
      },
    ).finally(() => { if (current.current === sessionId) setLoading(false); });
  }, [sessionId]);

  // A different session starts empty; a refresh of the same one keeps its last snapshot. Without a
  // session (a new task) there is no graph to read: Core refuses the read, and the page shows nothing.
  useEffect(() => {
    setGraph(undefined);
    setError(undefined);
    if (sessionId) load();
  }, [sessionId, load]);

  const behind = graphBehind(graph, events, sessionId);
  const refresh = <IconButton label={labels.runtimeRefresh} size="sm" icon={<Icon name="refresh" size={13} />} disabled={loading} onClick={load} />;

  if (!sessionId) return null;
  const groups = graph ? groupNodes(graph.nodes) : undefined;
  const empty = groups && GROUPS.every(({ id }) => groups[id].length === 0) && graph?.attention.length === 0;
  return (
    <>
      <InspectorSection
        title={labels.ctxTitle}
        badge={loading && graph ? <span className="tp-pane-count" role="status">{labels.ctxRefreshing}</span> : undefined}
        action={refresh}
      >
        <p className="tp-pane-muted">{labels.contextEvidenceHint}</p>
        {error !== undefined && (graphRaced(error)
          ? <p className="tp-pane-error" role="alert">{labels.ctxChanged}</p>
          : <RegionErrorBanner error={error} labels={labels} onRetry={load} />)}
        {behind && !loading && (
          <p className="ctx-behind" role="status">
            <Icon name="refresh" size={12} />
            <span>{labels.ctxBehind}</span>
            <button type="button" className="link-btn" onClick={load}>{labels.runtimeRefresh}</button>
          </p>
        )}
        {!graph && loading && <div className="ctx-skeleton" aria-busy="true"><span /><span /><span /></div>}
        {empty && <p className="tp-pane-muted">{labels.ctxEmpty}</p>}
      </InspectorSection>

      {graph && graph.attention.length > 0 && (
        <InspectorSection title={labels.contextAttention} badge={<span className="tp-pane-count">{graph.attention.length}</span>}>
          <ol className="ctx-attention">
            {graph.attention.map((item) => (
              <li key={item.nodeId} className={`ctx-attention-item tone-${contextTone(item.reason, item.freshness)}`}>
                <span className="ctx-attention-reason"><Word value={item.reason} labels={labels} /></span>
                <span className="ctx-node-summary" title={item.summary}>{item.summary || item.nodeId}</span>
                <span className="ctx-node-meta">
                  <Word value={item.validation} labels={labels} />
                  <Word value={item.freshness} labels={labels} />
                </span>
                <code className="ctx-node-ref" title={item.sourceRef}>{item.sourceRef}</code>
              </li>
            ))}
          </ol>
        </InspectorSection>
      )}

      {groups && GROUPS.map(({ id, title }) => <Group key={id} title={String(labels[title])} nodes={groups[id]} labels={labels} />)}

      {graph && (
        <p className="tp-pane-muted ctx-foot">
          {(graph.truncated || graph.prunedThrough > 0) && <>{labels.ctxTruncated} </>}
          {graph.rejectedCandidates > 0 && <>{labels.contextCandidatesRejected}: {graph.rejectedCandidates} · </>}
          {labels.ctxSnapshot
            .replace("{version}", String(graph.stateVersion))
            .replace("{time}", new Date(graph.capturedAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }))}
        </p>
      )}
    </>
  );
}

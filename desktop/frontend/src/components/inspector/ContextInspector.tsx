/*
 * The Inspector's Context page body (DT-02b, COGNITIVE_WORKSPACE_DESIGN.md §5): Core's context graph for
 * the session (GetContextGraph), read-only. Attention first, a counterexample or a stale check on top,
 * then the nodes in groups. A refresh keeps the last snapshot on screen; the page says when the run has
 * moved past it, when Core's projection raced a change, and when this Core has no context graph at all.
 *
 * The snapshot is the one the thread's whisper reads (lib/context-graph-store.ts, CP-F08): opening the
 * page reads it again once, a whisper's click brings its item into view, and a source that is a file of
 * the session's checkout can be opened in the IDE; every other source is shown as what it is.
 */
import { useEffect, useMemo, useRef, useState } from "react";
import { clearContextFocus, useContextFocus, useContextGraph } from "../../lib/context-graph-store";
import { contextTone, contextWord, dedupeAttention, graphBehind, graphRaced, groupNodes, sourceKind, sourceWord, type ContextGroup } from "../../lib/context-inspector";
import type { ContextNode } from "../../lib/context-evidence-types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { fill } from "../../lib/i18n/fill";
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

/** Where a node's source is: what kind it is, its ref, and for a checkout file the way to open it. */
function SourceLine({ node, labels, onOpenSource }: { node: Pick<ContextNode, "kind" | "summary" | "sourceRef">; labels: AppCopy; onOpenSource?: (path: string) => void }) {
  const kind = sourceKind(node);
  return (
    <span className="ctx-source">
      <span className={`ctx-source-kind is-${kind}`}>{sourceWord(kind, labels)}</span>
      <code className="ctx-node-ref" title={node.sourceRef}>{node.sourceRef}</code>
      {kind === "file" && onOpenSource && (
        <button type="button" className="link-btn ctx-source-open" onClick={() => onOpenSource(node.sourceRef)}>{labels.ctxOpenSource}</button>
      )}
    </span>
  );
}

function NodeRow({ node, labels, onOpenSource }: { node: ContextNode; labels: AppCopy; onOpenSource?: (path: string) => void }) {
  const tone = contextTone("", node.freshness);
  return (
    <li className={`ctx-node tone-${tone}`} data-node-id={node.id}>
      <span className="ctx-node-summary" title={node.summary || node.id}>{node.summary || node.id}</span>
      <span className="ctx-node-meta">
        {node.status && <code className="ctx-word is-raw">{node.status}</code>}
        <Word value={node.validation} labels={labels} />
        <Word value={node.freshness} labels={labels} />
      </span>
      <SourceLine node={node} labels={labels} onOpenSource={onOpenSource} />
    </li>
  );
}

function Group({ title, nodes, labels, onOpenSource }: { title: string; nodes: ContextNode[]; labels: AppCopy; onOpenSource?: (path: string) => void }) {
  const [all, setAll] = useState(false);
  if (nodes.length === 0) return null;
  const shown = all ? nodes : nodes.slice(0, GROUP_SHOWN);
  return (
    <InspectorSection
      title={title}
      badge={<span className="tp-pane-count">{nodes.length}</span>}
      action={nodes.length > GROUP_SHOWN && (
        <button type="button" className="link-btn" onClick={() => setAll(!all)}>
          {all ? labels.ctxShowFewer : fill(labels.ctxShowAll, { count: nodes.length })}
        </button>
      )}
    >
      <ol className="ctx-nodes">{shown.map((node) => <NodeRow key={node.id} node={node} labels={labels} onOpenSource={onOpenSource} />)}</ol>
    </InspectorSection>
  );
}

export function ContextInspector({ sessionId, events, labels, onOpenSource }: {
  sessionId: string;
  events: RuntimeEvent[];
  labels: AppCopy;
  /** Opens a checkout file of this session in the IDE (useIdeNavigate); absent where nothing can. */
  onOpenSource?: (path: string) => void;
}) {
  const { graph, error, loading, load } = useContextGraph(sessionId, false);
  const focus = useContextFocus();
  const attentionRef = useRef<HTMLOListElement | null>(null);
  const [flash, setFlash] = useState("");

  // Opening the page, or another session on it, reads Core's graph again; the shared snapshot stays on
  // screen meanwhile. Without a session (a new task) there is no graph: Core refuses the read for "".
  useEffect(() => {
    if (sessionId) void load();
  }, [sessionId, load]);

  // A whisper's click: its item comes into view and is marked for a moment. The focus is used once, so
  // coming back to the page later does not mark it again.
  useEffect(() => {
    if (!focus || focus.sessionId !== sessionId || !graph) return;
    clearContextFocus(focus.nonce);
    const item = [...(attentionRef.current?.querySelectorAll<HTMLElement>("[data-node-id]") ?? [])].find((element) => element.dataset.nodeId === focus.nodeId);
    if (!item) return;
    item.scrollIntoView?.({ block: "nearest" });
    setFlash(focus.nodeId);
  }, [focus, sessionId, graph]);
  useEffect(() => {
    if (!flash) return;
    const timer = window.setTimeout(() => setFlash(""), 1600);
    return () => window.clearTimeout(timer);
  }, [flash]);

  // Each node once, for its most pressing reason: the list, its count and "empty" all agree.
  const attention = useMemo(() => dedupeAttention(graph?.attention ?? []), [graph]);
  const behind = graphBehind(graph, events, sessionId);
  const refresh = <IconButton label={labels.runtimeRefresh} size="sm" icon={<Icon name="refresh" size={13} />} disabled={loading} onClick={() => void load()} />;

  if (!sessionId) return null;
  const groups = graph ? groupNodes(graph.nodes) : undefined;
  const empty = groups && GROUPS.every(({ id }) => groups[id].length === 0) && attention.length === 0;
  return (
    <>
      <InspectorSection
        title={labels.ctxTitle}
        badge={(
          <>
            <span className="ctx-about" role="img" aria-label={`${labels.ctxAbout}: ${labels.contextEvidenceHint}`} title={labels.contextEvidenceHint}>
              <Icon name="about" size={12} />
            </span>
            {loading && graph && <span className="tp-pane-count" role="status">{labels.ctxRefreshing}</span>}
          </>
        )}
        action={refresh}
      >
        {error !== undefined && (graphRaced(error)
          ? <p className="tp-pane-error" role="alert">{labels.ctxChanged}</p>
          : <RegionErrorBanner error={error} labels={labels} onRetry={() => void load()} />)}
        {behind && !loading && (
          <p className="ctx-behind" role="status">
            <Icon name="refresh" size={12} />
            <span>{labels.ctxBehind}</span>
            <button type="button" className="link-btn" onClick={() => void load()}>{labels.runtimeRefresh}</button>
          </p>
        )}
        {!graph && loading && <div className="ctx-skeleton" aria-busy="true"><span /><span /><span /></div>}
        {empty && <p className="tp-pane-muted">{labels.ctxEmpty}</p>}
      </InspectorSection>

      {graph && attention.length > 0 && (
        <InspectorSection title={labels.contextAttention} badge={<span className="tp-pane-count">{attention.length}</span>}>
          <ol className="ctx-attention" ref={attentionRef}>
            {attention.map((item) => {
              const node = graph.nodes.find((candidate) => candidate.id === item.nodeId);
              return (
                <li
                  key={item.nodeId}
                  data-node-id={item.nodeId}
                  className={`ctx-attention-item tone-${contextTone(item.reason, item.freshness)}${flash === item.nodeId ? " is-flash" : ""}`}
                >
                  <span className="ctx-attention-reason"><Word value={item.reason} labels={labels} /></span>
                  <span className="ctx-node-summary" title={item.summary}>{item.summary || item.nodeId}</span>
                  <span className="ctx-node-meta">
                    <Word value={item.validation} labels={labels} />
                    <Word value={item.freshness} labels={labels} />
                  </span>
                  <SourceLine node={{ kind: node?.kind ?? "", summary: node?.summary, sourceRef: item.sourceRef }} labels={labels} onOpenSource={onOpenSource} />
                </li>
              );
            })}
          </ol>
        </InspectorSection>
      )}

      {groups && GROUPS.map(({ id, title }) => <Group key={id} title={String(labels[title])} nodes={groups[id]} labels={labels} onOpenSource={onOpenSource} />)}

      {graph && (
        <p className="tp-pane-muted ctx-foot">
          {(graph.truncated || graph.prunedThrough > 0) && <>{labels.ctxTruncated} </>}
          {graph.rejectedCandidates > 0 && <>{labels.contextCandidatesRejected}: {graph.rejectedCandidates} · </>}
          {fill(labels.ctxSnapshot, {
            version: graph.stateVersion,
            time: new Date(graph.capturedAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }),
          })}
        </p>
      )}
    </>
  );
}

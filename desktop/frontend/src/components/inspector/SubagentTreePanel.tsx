import { phaseLabel, type SessionStatusLabels } from "../../app/presentation-model";
import { PHASE_HINT, sessionPhase } from "../../lib/session-phase";
import type { SubagentNode } from "../../types";
import { PhaseMark } from "../sessions/PhaseMark";
import { InspectorSection } from "./Section";

type Labels = SessionStatusLabels & {
  title: string;
  empty: string;
  imported: string;
};

type Props = {
  nodes: SubagentNode[];
  labels: Labels;
  onOpenSession: (sessionId: string) => void;
};

function TreeNode({
  node,
  depth,
  labels,
  onOpenSession,
}: {
  node: SubagentNode;
  depth: number;
  labels: Labels;
  onOpenSession: (sessionId: string) => void;
}) {
  // A child's status in the words, glyph and tone of the sidebar and All Sessions (module-2-agents DESIGN §2).
  const phase = sessionPhase(node.status, node.active);
  const branch = node.runtime.branch;
  return (
    <div className="subagent-tree-node" style={{ "--subagent-depth": depth } as React.CSSProperties}>
      <button type="button" onClick={() => onOpenSession(node.sessionId)}>
        <span className="subagent-state">
          <PhaseMark phase={phase} size={13} />
        </span>
        <span className="subagent-tree-copy">
          <strong>{node.goal}</strong>
          <small>
            {node.mode === "imported" && `${labels.imported} · `}
            <span className={`subagent-status ${PHASE_HINT[phase]}`}>{phaseLabel(labels, phase, node.status)}</span>
            {branch && ` · ${branch}`}
          </small>
        </span>
      </button>
      {(node.children || []).map((child) => (
        <TreeNode
          key={child.sessionId}
          node={child}
          depth={depth + 1}
          labels={labels}
          onOpenSession={onOpenSession}
        />
      ))}
    </div>
  );
}

// The subagent/execution hierarchy for the selected session; each row opens the child session.
export function SubagentTreePanel({ nodes, labels, onOpenSession }: Props) {
  return (
    <InspectorSection
      title={labels.title}
      badge={nodes.length > 0 && <span className="tp-pane-count">{nodes.length}</span>}
    >
      {nodes.length > 0 ? (
        <div className="subagent-tree">
          {nodes.map((node) => (
            <TreeNode
              key={node.sessionId}
              node={node}
              depth={0}
              labels={labels}
              onOpenSession={onOpenSession}
            />
          ))}
        </div>
      ) : (
        <p className="tp-pane-muted">{labels.empty}</p>
      )}
    </InspectorSection>
  );
}

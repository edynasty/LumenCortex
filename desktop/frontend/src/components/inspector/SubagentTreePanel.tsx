import { phaseLabel, type SessionStatusLabels } from "../../app/presentation-model";
import { PHASE_HINT, sessionPhase } from "../../lib/session-phase";
import type { SubagentNode } from "../../types";
import type { AppCopy } from "../../lib/i18n/app-copy";
import { ChildRecoveryPanel } from "./ChildRecoveryPanel";
import { PhaseMark } from "../sessions/PhaseMark";
import { InspectorSection } from "./Section";

type Labels = SessionStatusLabels & {
  title: string;
  empty: string;
  imported: string;
  incomplete: string;
  withdrawn: string;
  childRecovery: AppCopy["childRecovery"];
};

type Props = {
  nodes: SubagentNode[];
  incomplete?: boolean;
  parentId?: string;
  workspaceGeneration?: number;
  labels: Labels;
  onOpenSession: (sessionId: string) => void;
};

function TreeNode({
  node, depth, labels, onOpenSession, parentId, workspaceGeneration,
}: Omit<Props, "nodes"> & { node: SubagentNode; depth: number }) {
  // A child's status in the words, glyph and tone of the sidebar and All Sessions (module-2-agents DESIGN §2).
  const phase = sessionPhase(node.status, node.active);
  const branch = node.runtime?.branch;
  return (
    <div className="subagent-tree-node" style={{ "--subagent-depth": depth } as React.CSSProperties}>
      <button type="button" disabled={node.withdrawn} onClick={() => onOpenSession(node.sessionId)}>
        <span className="subagent-state">
          <PhaseMark phase={phase} size={13} />
        </span>
        <span className="subagent-tree-copy">
          <strong>{node.withdrawn ? labels.withdrawn : node.goal}</strong>
          <small>
            {node.mode === "imported" && `${labels.imported} · `}
            <span className={`subagent-status ${PHASE_HINT[phase]}`}>{phaseLabel(labels, phase, node.status)}</span>
            {branch && ` · ${branch}`}
          </small>
        </span>
      </button>
      {workspaceGeneration !== undefined && parentId && node.mode !== "imported" && !node.withdrawn && (
        <ChildRecoveryPanel
          key={`${workspaceGeneration}:${parentId}:${node.sessionId}`}
          parentId={node.parentSessionId || parentId}
          childId={node.sessionId}
          generation={workspaceGeneration}
          labels={labels.childRecovery}
        />
      )}
      {(node.children || []).map((child) => (
        <TreeNode
          key={child.sessionId}
          node={child}
          depth={depth + 1}
          parentId={node.sessionId}
          workspaceGeneration={workspaceGeneration}
          labels={labels}
          onOpenSession={onOpenSession}
        />
      ))}
    </div>
  );
}

// The subagent/execution hierarchy for the selected session; each row opens the child session.
export function SubagentTreePanel({ nodes, incomplete, ...tree }: Props) {
  const { labels } = tree;
  return (
    <InspectorSection
      title={labels.title}
      badge={nodes.length > 0 && <span className="tp-pane-count">{nodes.length}</span>}
    >
      {incomplete && <p className="tp-pane-muted" role="status">{labels.incomplete}</p>}
      {nodes.length > 0 ? (
        <div className="subagent-tree">
          {nodes.map((node) => (
            <TreeNode
              key={node.sessionId}
              node={node}
              depth={0}
              {...tree}
            />
          ))}
        </div>
      ) : !incomplete && <p className="tp-pane-muted">{labels.empty}</p>}
    </InspectorSection>
  );
}

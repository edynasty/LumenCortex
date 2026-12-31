package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/edynasty/LumenCortex/internal/taskstate"
)

const (
	MaxSubagentTreeDepth = 4
	MaxSubagentTreeNodes = 100
)

// SubagentTreeRow is one preorder visit. A Host withdrawal is an identity-only
// stub; an ordinary withdrawal retains the descriptive runtime and lifecycle.
type SubagentTreeRow struct {
	Depth        int
	ParentID     string
	Kind         string
	Withdrawn    bool
	Session      Session
	Mode         string
	Binding      json.RawMessage
	Delivery     *taskstate.DeliveryResult
	Verification *taskstate.VerificationRecord
	TooLarge     bool
}

// SubagentTree takes one read snapshot for the DFS, source fences and selected
// bodies. A positive hostLimit selects the bounded, branch-pruning Host view.
func (s *Store) SubagentTree(ctx context.Context, root string, hostLimit int) ([]SubagentTreeRow, bool, error) {
	// Most sessions never spawn. Don't start a transaction or build a recursive
	// queue for an empty tree. A positive hint confers no access inside the read.
	const hasChildren = `SELECT EXISTS(SELECT 1 FROM session_relations WHERE parent_session_id=?)`
	var anyChildren bool
	if hostLimit == 0 {
		if err := s.db.QueryRowContext(ctx, hasChildren, root).Scan(&anyChildren); err != nil || !anyChildren {
			return nil, false, err
		}
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if hostLimit > 0 {
		if _, err := getSession(ctx, tx, root); err != nil {
			return nil, false, err
		}
		if _, fenced, err := sessionFence(ctx, tx, root); err != nil {
			return nil, false, err
		} else if fenced {
			return nil, false, ErrFenced
		}
		if err := tx.QueryRowContext(ctx, hasChildren, root).Scan(&anyChildren); err != nil || !anyChildren {
			return nil, false, err
		}
	}
	edges, incomplete, err := treeEdges(ctx, tx, root, hostLimit > 0)
	if err != nil || len(edges) == 0 {
		return nil, incomplete, err
	}
	tree, err := projectTree(ctx, tx, edges, hostLimit)
	return tree, incomplete, err
}

// SQLite's recursive queue takes the deepest entry first, oldest sibling
// first. rowid is the tie-breaker of idx_session_relations_parent. Page raw
// relations BEFORE filtering their kinds. Only queue identities, never bodies:
// a wide branch can lose its entire budget to an earlier sibling's descendants.
const subagentEdges = `WITH RECURSIVE walk(depth,created,rid,parent,id,kind,withdrawn,missing) AS (
  SELECT 0,'',0,'',?1,'',0,0
  UNION ALL
  SELECT w.depth+1,r.created_at,r.rowid,w.id,r.child_session_id,r.kind,
         EXISTS(SELECT 1 FROM source_fences WHERE scope_kind='session' AND scope_ref=r.child_session_id),
         NOT EXISTS(SELECT 1 FROM sessions WHERE id=r.child_session_id)
  FROM walk w JOIN session_relations r ON r.rowid IN (
    SELECT rowid FROM session_relations WHERE parent_session_id=w.id ORDER BY created_at,rowid LIMIT ?2
  )
  WHERE w.depth < ?3 AND NOT w.missing AND NOT (?4 AND w.withdrawn)
    AND (w.depth=0 OR w.kind IN ('subagent','execution'))
  ORDER BY 1 DESC,2,3
)
SELECT depth,rid,parent,id,kind,withdrawn,missing,
       CASE WHEN depth=?3 THEN EXISTS(SELECT 1 FROM session_relations WHERE parent_session_id=walk.id) ELSE 0 END
FROM walk WHERE depth>0`

type treeEdge struct {
	// Only these two fields cross back into SQLite for projection.
	RID              int64
	Withdrawn        bool
	depth            int
	parent, id, kind string
}

func treeEdges(ctx context.Context, tx *sql.Tx, root string, host bool) ([]treeEdge, bool, error) {
	rows, err := tx.QueryContext(ctx, subagentEdges, root, MaxSubagentTreeNodes, MaxSubagentTreeDepth, host)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var edges []treeEdge
	var siblings [MaxSubagentTreeDepth + 2]int
	incomplete := false
	for rows.Next() {
		var e treeEdge
		var missing, truncated bool
		if err := rows.Scan(&e.depth, &e.RID, &e.parent, &e.id, &e.kind, &e.Withdrawn, &missing, &truncated); err != nil {
			return nil, false, err
		}
		siblings[e.depth]++
		siblings[e.depth+1] = 0
		incomplete = incomplete || siblings[e.depth] == MaxSubagentTreeNodes
		if len(edges) == MaxSubagentTreeNodes && e.depth > edges[len(edges)-1].depth {
			return edges, true, nil // any child beyond the cutoff, regardless of kind
		}
		if e.kind != "subagent" && e.kind != "execution" {
			continue
		}
		if len(edges) == MaxSubagentTreeNodes {
			return edges, true, nil
		}
		if host && e.Withdrawn {
			incomplete = true
		} else if missing {
			if !host {
				return nil, false, ErrNotFound
			}
			incomplete = true
			continue
		}
		incomplete = incomplete || truncated
		edges = append(edges, e)
	}
	return edges, incomplete, rows.Err()
}

// json_each keys restore preorder without sorting potentially large documents.
// Host stubs never join a body. The ordinary view still needs the binding, but
// no withdrawal reads Task State, goal, usage or final. Delivery/verification
// come from the last committed state, not the interactive inbox preview.
func projectTree(ctx context.Context, tx *sql.Tx, edges []treeEdge, limit int) ([]SubagentTreeRow, error) {
	raw, err := json.Marshal(edges)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT k.key,r.metadata_json,s.created_at,s.updated_at,s.status,s.agent_id,
		CASE WHEN ?2=0 THEN s.metadata_json WHEN length(CAST(s.metadata_json AS BLOB))<=?2 THEN coalesce(s.metadata_json -> '$.runtime','null') END,
		s.harness,coalesce(s.harness_remote_id,''),s.harness_paths_json,s.harness_settings_json,s.retry_contract_json,
		s.model_ref,CASE WHEN NOT (k.value->>'Withdrawn') THEN s.goal END,
		CASE WHEN NOT (k.value->>'Withdrawn') THEN s.final END,CASE WHEN NOT (k.value->>'Withdrawn') THEN s.usage_json END,
		s.current_run_id,t.version,CASE WHEN ?2=0 OR length(CAST(t.json AS BLOB))<=?2 THEN t.json END
		FROM json_each(?1) k JOIN session_relations r ON r.rowid=k.value->>'RID'
		JOIN sessions s ON s.id=r.child_session_id
		LEFT JOIN task_states t ON t.rowid=CASE WHEN NOT (k.value->>'Withdrawn') THEN
			(SELECT rowid FROM task_states WHERE session_id=s.id ORDER BY version DESC LIMIT 1) END
		WHERE ?2=0 OR NOT (k.value->>'Withdrawn')`, string(raw), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SubagentTreeRow, len(edges))
	for i, e := range edges {
		out[i] = SubagentTreeRow{Depth: e.depth, ParentID: e.parent, Kind: e.kind, Withdrawn: e.Withdrawn, Session: Session{ID: e.id}}
	}
	for rows.Next() {
		var i int
		var v Session
		var created, updated string
		var agent, model, goal, final, retry sql.NullString
		var metadata, relation, usage, state, paths, settings []byte
		var version sql.NullInt64
		if err := rows.Scan(&i, &relation, &created, &updated, &v.Status, &agent, &metadata,
			&v.Executor.Harness, &v.Executor.RemoteID, &paths, &settings, &retry,
			&model, &goal, &final, &usage, &v.CurrentRunID, &version, &state); err != nil {
			return nil, err
		}
		if err := v.decodeContracts(paths, settings, retry); err != nil {
			return nil, err
		}
		row := &out[i]
		if metadata == nil || version.Valid && state == nil {
			row.TooLarge = true
			continue
		}
		var meta struct {
			Mode string `json:"mode"`
		}
		_ = json.Unmarshal(relation, &meta)
		row.Mode = meta.Mode
		row.Binding = metadata
		if limit == 0 {
			v.Metadata = metadata
			row.Binding, err = v.RuntimeBinding()
			if err != nil {
				return nil, err
			}
		}
		value := &row.Session
		value.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		value.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		value.Status, value.AgentID = v.Status, agent.String
		if !row.Withdrawn {
			value.ModelRef, value.Goal, value.Usage, value.CurrentRunID = model.String, goal.String, usage, v.CurrentRunID
			if final.Valid {
				value.Final = &final.String
			}
			if version.Valid {
				decoded, err := taskstate.Decode(version.Int64, state)
				if err != nil {
					return nil, err
				}
				row.Delivery, row.Verification = decoded.DeliveryResult, decoded.Verification
			}
		}
	}
	return out, rows.Err()
}

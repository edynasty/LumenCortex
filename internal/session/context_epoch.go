package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// ContextBaseline reuses the pinned Task State version, not a copy of its content.
func (s *Store) ContextBaseline(ctx context.Context, owner RunOwner) (taskstate.State, error) {
	var version int64
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT s.context_base_version,t.json FROM sessions s LEFT JOIN task_states t ON t.session_id=s.id AND t.version=s.context_base_version WHERE s.id=? AND s.current_run_id=? AND s.run_epoch=? AND s.status='running'`, owner.SessionID, owner.RunID, owner.Epoch).Scan(&version, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return taskstate.State{}, ErrRunSuperseded
	}
	if err != nil {
		return taskstate.State{}, err
	}
	if version > 0 && len(raw) == 0 {
		return taskstate.State{}, errors.New("missing ContextEpoch baseline")
	}
	return taskstate.Decode(version, raw)
}

type removedRecoveryTools struct {
	Names   []string `json:"removedTools,omitempty"`
	Omitted int      `json:"omittedTools,omitempty"`
}

// DescribeRecoveryTools projects the original catalog minus this Run's tool
// grant in contract order. Keep names only; malformed legacy identifiers and
// overflow contribute to the omitted count, never to the transcript body.
func (start *RunStart) DescribeRecoveryTools(reserved []string, offered []protocol.ToolSpec) {
	available := make(map[string]struct{}, len(offered))
	for _, tool := range offered {
		available[tool.Name] = struct{}{}
	}
	var removed removedRecoveryTools
	for _, name := range reserved {
		if _, ok := available[name]; ok {
			continue
		}
		if len(removed.Names) == 16 || name == "" || len(name) > 128 || !validToolName(name) {
			removed.Omitted++
			continue
		}
		removed.Names = append(removed.Names, name)
	}
	start.removedTools = removed
}

// A recovery notice projects bounded tool removals, inspection receipts and verified local spawn identities.
// Never includes arguments, pre-state, output, error text, reasoning, or an inferred side effect.
func recoveryNotice(ctx context.Context, conn *sql.Conn, id string, removed removedRecoveryTools) (protocol.Message, bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT d.execution_id, d.tool_name, coalesce((SELECT h.result FROM hub_commands h WHERE h.session_id=d.session_id AND h.verb='effect.inspect' AND h.result->>'$.executionId'=d.execution_id ORDER BY h.created_at DESC,h.command_id DESC LIMIT 1),'') FROM derived_origins d WHERE d.session_id=? AND d.kind='execution' AND d.outcome='outcome_unknown' ORDER BY d.id LIMIT 9`, id)
	if err != nil {
		return protocol.Message{}, false, err
	}
	defer rows.Close()
	type item struct {
		ExecutionID string `json:"executionId"`
		Tool        string `json:"tool"`
		InspectorID string `json:"inspectionId,omitempty"`
		Observation string `json:"observation,omitempty"`
		Decision    string `json:"decision,omitempty"`
		ChildID     string `json:"childId,omitempty"`
	}
	var effects []item
	var more bool
	for rows.Next() {
		var it item
		var raw string
		if err := rows.Scan(&it.ExecutionID, &it.Tool, &raw); err != nil {
			return protocol.Message{}, false, err
		}
		if len(effects) == 8 {
			more = true
			break
		}
		if err := checkID("execution id", it.ExecutionID); err != nil {
			return protocol.Message{}, false, err
		}
		if len(it.Tool) == 0 || len(it.Tool) > 128 || !validToolName(it.Tool) {
			return protocol.Message{}, false, ErrInvalid
		}
		if raw != "" {
			r, err := decodeReceipt(raw, verbInspect)
			if err != nil {
				return protocol.Message{}, false, err
			}
			if r.SessionID != id || r.ExecutionID != it.ExecutionID || r.Tool != it.Tool || checkID("inspection id", r.CommandID) != nil {
				return protocol.Message{}, false, ErrInvalid
			}
			it.InspectorID, it.Observation, it.Decision = r.CommandID, r.Observation, r.Decision
			if r.Observation == "child_created" {
				if checkID("spawned child", r.ChildID) != nil {
					return protocol.Message{}, false, ErrInvalid
				}
				it.ChildID = r.ChildID
			}
		}
		effects = append(effects, it)
	}
	if err := rows.Err(); err != nil {
		return protocol.Message{}, false, err
	}
	hasRemovals := len(removed.Names) != 0 || removed.Omitted != 0
	if len(effects) == 0 && !hasRemovals {
		return protocol.Message{}, false, nil
	}
	// A top-level parent has no parent-scoped Inspector receipt of its own. Only
	// the original dispatch's claim, matching relation and native launch contract
	// can identify its child. A missing tool response alone proves nothing.
	for i := range effects {
		it := &effects[i]
		if it.InspectorID != "" || (it.Tool != "spawn_subagent" && it.Tool != "start_task") {
			continue
		}
		var observed ChildInspectionReceipt
		if err := conn.QueryRowContext(ctx, `SELECT coalesce(current_run_id,''),run_epoch FROM sessions WHERE id=?`, id).Scan(&observed.RunID, &observed.RunEpoch); err != nil {
			return protocol.Message{}, false, err
		}
		src, err := loadSource(ctx, conn, id, it.ExecutionID)
		if err != nil {
			return protocol.Message{}, false, err
		}
		if err := resolveSpawn(ctx, conn, id, src, &observed); err != nil {
			return protocol.Message{}, false, err
		}
		it.ChildID, it.Observation, it.Decision = observed.ChildID, observed.Observation, observed.Decision
	}
	raw, err := json.Marshal(struct {
		Effects []item `json:"unknownEffects"`
		More    bool   `json:"more"`
		removedRecoveryTools
	}{effects, more, removed})
	header := "[runtime] Recovery evidence: these execution outcomes remain unknown. Inspection is not authorization to replay.\n"
	if hasRemovals {
		header = "[runtime] Recovery evidence: removed tools are unavailable in this run. Any listed execution outcomes remain unknown. This notice is not authorization to act or replay.\n"
	}
	return protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: header + string(raw)}, true, err
}

const contextDeltaHeader = "[runtime] Task State update for run epoch "

// IsContextDelta reports whether m is a Task State update row. It restates the thread's governed items
// (notes), so a reader of another thread gets them from that thread's Task State, never from the row.
func IsContextDelta(m protocol.Message) bool {
	return m.Origin == protocol.OriginRuntimeNotice && strings.HasPrefix(m.Content, contextDeltaHeader)
}

// RetiredContextDelta replaces the text of a Task State update behind a block that already includes it.
const RetiredContextDelta = "[runtime] An earlier Task State update. The Task State block already includes it."

// ContextDelta is relative to the fixed baseline, never to another delta. A later notice
// therefore needs no earlier notice to interpret it. Keep unchanged surrounding lines out of storage.
func ContextDelta(base, current string, epoch int64) protocol.Message {
	before, after := strings.Split(base, "\n"), strings.Split(current, "\n")
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	b, a := len(before), len(after)
	for b > prefix && a > prefix && before[b-1] == after[a-1] {
		b--
		a--
	}
	// Joining zero lines and joining a single blank line both yield the empty string.
	text := fmt.Sprintf(contextDeltaHeader+"%d. This replaces earlier updates in this run. In the original Task State block, after line %d replace %d lines with %d lines:\n%s", epoch, prefix, b-prefix, a-prefix, strings.Join(after[prefix:a], "\n"))
	return protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: text}
}

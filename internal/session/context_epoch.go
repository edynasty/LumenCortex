package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

// ContextEpoch pins the physical Task State block and the inclusive transcript
// floor of updates to it. Route is the inherited wire-route digest, if any.
type ContextEpoch struct {
	State   taskstate.State
	FromSeq int64
	Route   string
}

// Choose the predecessor BEFORE testing eligibility. An unknown or unmeasured
// main breaks continuity; only a proven pre-send failure can be skipped. An
// answer below the floor predates a cold Start, even if that Run sent nothing.
const epochPredecessor = ` LEFT JOIN request_envelopes p ON p.rowid=(
	SELECT rowid FROM request_envelopes WHERE session_id=s.id AND purpose='main' AND state<>'failed'
	ORDER BY rowid DESC LIMIT 1)
	AND p.state='answered' AND p.lineage_complete=1 AND p.answered_seq>=s.context_base_seq `

// A new constraint decision must be authoritative in the head, not a correction
// of an older Run's decision. Compare only that field, not unrelated Start edits.
const sameEpochConstraints = `coalesce((SELECT json_extract(json,'$.constraints') FROM task_states
	WHERE session_id=s.id AND version=s.context_base_version),'[]') =
	coalesce((SELECT json_extract(json,'$.constraints') FROM task_states
	WHERE session_id=s.id ORDER BY version DESC LIMIT 1),'[]')`

// contextCacheWarm is a local reuse policy, not evidence of a provider hit.
func contextCacheWarm(shape PrefixShape, updated, at time.Time) bool {
	if shape.DisableCache || updated.IsZero() || updated.After(at) {
		return false
	}
	var ttl time.Duration
	switch shape.CacheTTL {
	case "", "5m":
		ttl = 5 * time.Minute
	case "1h":
		ttl = time.Hour
	case "24h":
		ttl = 24 * time.Hour
	default:
		return false
	}
	return at.Sub(updated) < ttl
}

func beginContextEpoch(ctx context.Context, conn *sql.Conn, id string, next int64, inherit bool) error {
	if inherit {
		var raw, updated string
		err := conn.QueryRowContext(ctx, `SELECT p.prefix_evidence_json,p.updated_at FROM sessions s`+epochPredecessor+`
			WHERE s.id=? AND p.prefix_evidence_json IS NOT NULL AND `+sameEpochConstraints, id).Scan(&raw, &updated)
		if err == nil {
			evidence, err := decodePrefixEvidence(raw)
			if err == nil && contextCacheWarm(evidence.Shape, parseTime(updated), time.Now()) {
				return nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	_, err := conn.ExecContext(ctx, `UPDATE sessions SET context_base_version=coalesce(
		(SELECT max(version) FROM task_states WHERE session_id=?1),0),context_base_seq=?2 WHERE id=?1`, id, next)
	return err
}

// LoadContextEpoch reads the pin and its predecessor in the same owner-checked
// snapshot. BeginRun decided warmth once; setup latency must not change the
// route check on the actual candidate or turn a retained pin into a fresh one.
func (s *Store) LoadContextEpoch(ctx context.Context, owner RunOwner) (ContextEpoch, error) {
	var version int64
	var from sql.NullInt64
	var raw []byte
	var route string
	err := s.db.QueryRowContext(ctx, `SELECT s.context_base_version,s.context_base_seq,t.json,
		coalesce(p.prefix_evidence_json->>'$.shape.route','') FROM sessions s
		LEFT JOIN task_states t ON t.session_id=s.id AND t.version=s.context_base_version`+epochPredecessor+`
		AND p.run_id IS NOT s.current_run_id
		WHERE s.id=? AND s.current_run_id=? AND s.run_epoch=? AND s.status='running'`,
		owner.SessionID, owner.RunID, owner.Epoch).Scan(&version, &from, &raw, &route)
	if errors.Is(err, sql.ErrNoRows) {
		return ContextEpoch{}, ErrRunSuperseded
	}
	if err != nil {
		return ContextEpoch{}, err
	}
	if !from.Valid || version > 0 && len(raw) == 0 {
		return ContextEpoch{}, errors.New("missing ContextEpoch baseline")
	}
	state, err := taskstate.Decode(version, raw)
	if err != nil {
		return ContextEpoch{}, err
	}
	return ContextEpoch{State: state, FromSeq: from.Int64, Route: route}, nil
}

// ContextBaseline reuses the pinned Task State version, not a copy of its content.
func (s *Store) ContextBaseline(ctx context.Context, owner RunOwner) (taskstate.State, error) {
	epoch, err := s.LoadContextEpoch(ctx, owner)
	return epoch.State, err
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
	rows, err := conn.QueryContext(ctx, `SELECT d.execution_id, d.tool_name, coalesce((SELECT h.result FROM hub_commands h WHERE h.session_id=d.session_id AND h.verb='effect.inspect' AND h.result->>'$.executionId'=d.execution_id ORDER BY h.created_at DESC,h.command_id DESC LIMIT 1),'')
		FROM derived_origins d WHERE d.session_id=? AND `+unknownRecoveryEffectSQL+` ORDER BY d.id LIMIT 9`, id)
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
const contextDeltaFormat = contextDeltaHeader + "%d. This replaces earlier updates to this block. In the original Task State block, after line %d replace %d lines with %d lines:"

// The issuing projection owns the replacement text. Accept only the exact
// ContextDelta framing, including its distinction between zero and one blank line.
func validDeltaTail(content string, epoch int64) bool {
	header, body, ok := strings.Cut(content, "\n")
	if !ok || epoch <= 0 || !utf8.ValidString(body) {
		return false
	}
	var issued int64
	var prefix, removed, added int
	if _, err := fmt.Sscanf(header, contextDeltaFormat, &issued, &prefix, &removed, &added); err != nil ||
		issued != epoch || prefix < 0 || removed < 0 || added < 0 || header != fmt.Sprintf(contextDeltaFormat, epoch, prefix, removed, added) {
		return false
	}
	return added == 0 && body == "" || added == strings.Count(body, "\n")+1
}

// IsContextDelta reports whether m is a Task State update row. It restates the thread's governed items
// (notes), so a reader of another thread gets them from that thread's Task State, never from the row.
func IsContextDelta(m protocol.Message) bool {
	return m.Origin == protocol.OriginRuntimeNotice && strings.HasPrefix(m.Content, contextDeltaHeader)
}

// MatchesContextDelta verifies a stored update against the reconstructed block
// without interpreting its replacement text as instructions. Only the issuing
// Run number comes from the notice; the entire message must match byte for byte.
func MatchesContextDelta(m protocol.Message, base, current string) bool {
	if !IsContextDelta(m) {
		return false
	}
	number, _, ok := strings.Cut(m.Content[len(contextDeltaHeader):], ".")
	if !ok {
		return false
	}
	epoch, err := strconv.ParseInt(number, 10, 64)
	return err == nil && epoch >= 0 && ContextDelta(base, current, epoch).Content == m.Content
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
	text := fmt.Sprintf(contextDeltaFormat+"\n%s", epoch, prefix, b-prefix, a-prefix, strings.Join(after[prefix:a], "\n"))
	return protocol.Message{Role: "user", Origin: protocol.OriginRuntimeNotice, Content: text}
}

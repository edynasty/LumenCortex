package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/protocol"
)

// ChildReadObservation is the body-free answer about one read-only call of a native child: whether its result is durably
// recorded. It never carries arguments, results, or any transcript text, and it writes nothing.
type ChildReadObservation struct {
	ParentID       string `json:"parentId"`
	SessionID      string `json:"sessionId"`
	RunID          string `json:"runId"`
	RunEpoch       int64  `json:"runEpoch"`
	RequestID      string `json:"requestId"`
	ToolCallDigest string `json:"toolCallDigest"`
	Observation    string `json:"observation"`
	Reason         string `json:"reason"`
}

// Observations of a read-only call. "unknown" names what the ledger cannot prove, never "never ran".
const (
	ReadResultRecorded = "result_recorded"
	ReadNotStarted     = "not_started"
	ReadUnknown        = "unknown"
)

// maxReadGroup bounds the tool rows examined after one answer. A group longer than this is unknown, never scanned further.
const maxReadGroup = 257

// readOnlyBuiltin reports whether a tool name is one of the builtin tools whose specification is read-only. Any other name,
// registered or not, is refused: an inspection observes nothing a write could have produced.
func readOnlyBuiltin(name string) bool {
	switch name {
	case "read_file", "list_dir", "search_text", "find_files":
		return true
	}
	return false
}

// ObserveChildRead answers from one read snapshot whether a read-only call of an interrupted or completed native child has a
// durable result. The request must be an answered main request of this child on the named Run, and the call must appear in
// that answer exactly once. Only the tool rows after that answer, up to the next non-tool row, are considered; a later answer
// with the same call id is never read. A synthetic interruption, a foreign-origin row, an ambiguous match or an over-long group
// is unknown, never a recorded result.
func (s *Store) ObserveChildRead(ctx context.Context, parentID, childID, runID string, epoch int64, requestID, toolCallID string) (ChildReadObservation, error) {
	for _, field := range []struct {
		name, value string
	}{{"parent session id", parentID}, {"child session id", childID}, {"run id", runID}, {"request id", requestID}} {
		if err := checkID(field.name, field.value); err != nil {
			return ChildReadObservation{}, err
		}
	}
	if err := checkLooseRef("tool call id", toolCallID, true); err != nil {
		return ChildReadObservation{}, err
	}
	if epoch <= 0 {
		return ChildReadObservation{}, fmt.Errorf("%w: run epoch", ErrInvalid)
	}
	snap, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChildReadObservation{}, err
	}
	defer snap.Rollback()
	if _, err := pin(ctx, snap, parentID, childID, runID, epoch); err != nil {
		return ChildReadObservation{}, err
	}
	var answered sql.NullInt64
	var state, reqRun, purpose string
	err = snap.QueryRowContext(ctx, `SELECT state, COALESCE(run_id,''), purpose, answered_seq FROM request_envelopes WHERE request_id = ? AND session_id = ?`,
		requestID, childID).Scan(&state, &reqRun, &purpose, &answered)
	if errors.Is(err, sql.ErrNoRows) {
		return ChildReadObservation{}, ErrNotFound
	}
	if err != nil {
		return ChildReadObservation{}, err
	}
	if state != "answered" || reqRun != runID || !answered.Valid || purpose != PurposeMain {
		return ChildReadObservation{}, fmt.Errorf("%w: request is not a main answer of the named run", ErrInvalidTransition)
	}
	var calls int
	var callName string
	if err := snap.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MIN(json_extract(c.value, '$.name')), '') FROM session_messages a, json_each(a.json, '$.tool_calls') c
		WHERE a.session_id = ? AND a.seq = ? AND a.role = 'assistant' AND json_extract(c.value, '$.id') = ?`,
		childID, answered.Int64, toolCallID).Scan(&calls, &callName); err != nil {
		return ChildReadObservation{}, err
	}
	if calls == 0 {
		return ChildReadObservation{}, ErrNotFound
	}
	if calls != 1 || !readOnlyBuiltin(callName) {
		return ChildReadObservation{}, fmt.Errorf("%w: call is not a single read-only call", ErrInvalidTransition)
	}
	obs := ChildReadObservation{ParentID: parentID, SessionID: childID, RunID: runID, RunEpoch: epoch, RequestID: requestID,
		ToolCallDigest: config.Digest([]byte(toolCallID)), Observation: ReadUnknown, Reason: "no_durable_result"}
	group, err := snap.QueryContext(ctx, `SELECT t.role, json_extract(t.json, '$.tool_call_id'), json_extract(t.json, '$.name'), json_extract(t.json, '$.origin')
		FROM session_messages t WHERE t.session_id = ? AND t.seq > ? ORDER BY t.seq LIMIT ?`, childID, answered.Int64, maxReadGroup)
	if err != nil {
		return ChildReadObservation{}, err
	}
	defer group.Close()
	matches, seen, ended := 0, 0, false
	var origin sql.NullString
	for group.Next() {
		var role string
		var id, name, org sql.NullString
		if err := group.Scan(&role, &id, &name, &org); err != nil {
			return ChildReadObservation{}, err
		}
		if role != "tool" {
			ended = true
			break
		}
		seen++
		if id.String == toolCallID {
			matches++
			if name.String == callName {
				origin = org
			} else {
				matches += 2
			}
		}
	}
	if err := group.Err(); err != nil {
		return ChildReadObservation{}, err
	}
	if !ended && seen >= maxReadGroup {
		obs.Reason = "group_truncated"
		return obs, nil
	}
	switch {
	case matches == 0:
		return obs, nil
	case matches != 1:
		obs.Reason = "ambiguous_result"
		return obs, nil
	case origin.Valid && origin.String == protocol.OriginToolInterrupted:
		obs.Reason = "synthetic_interruption"
		return obs, nil
	case origin.Valid && origin.String == protocol.OriginToolNotStarted:
		obs.Observation, obs.Reason = ReadNotStarted, "pre_dispatch_refusal"
		return obs, nil
	case origin.Valid && origin.String != "":
		obs.Reason = "foreign_origin"
		return obs, nil
	}
	obs.Observation, obs.Reason = ReadResultRecorded, "durable_tool_result"
	return obs, nil
}

package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// CheckpointChildLaunchAborted is the durable checkpoint reason written when an execution
	// child aborts before its first Run after creating a worktree checkout that Core preserves
	// on disk under DT04-CR-19 Sol Option A. Protected by pruneCheckpoints.
	CheckpointChildLaunchAborted = "child.launch_aborted"

	// ChildLaunchAbortStageProvisionBinding records an abort after Git created the checkout
	// directory but before Core committed the runtime worktree binding.
	ChildLaunchAbortStageProvisionBinding = "provisioning_binding_failed"
	// ChildLaunchAbortStageFirstRunRefused records an abort after the runtime worktree binding
	// committed but before the child's first Run committed.
	ChildLaunchAbortStageFirstRunRefused = "first_run_refused"

	maxLaunchAbortTextBytes = 1024
)

// ErrChildLaunchAborted reports a child session whose first launch aborted before its first Run
// after creating a worktree checkout that Core cannot safely auto-remove (DT04-CR-19 Sol Option A).
// The child remains unschedulable with explicit resource attribution and a persisted local-disposal
// obligation until its checkout and Git worktree registration are resolved locally and the
// unstarted session is discarded or deleted.
var ErrChildLaunchAborted = fmt.Errorf("%w: child launch aborted before first run; dispose checkout locally and discard session", ErrChildLaunchContract)

// ChildLaunchAbort is the durable recovery and local-disposal obligation persisted for an
// unstarted execution child whose launch aborted after worktree creation.
type ChildLaunchAbort struct {
	SessionID                      string    `json:"sessionId"`
	ParentSessionID                string    `json:"parentSessionId"`
	Stage                          string    `json:"stage"`
	Cause                          string    `json:"cause"`
	CleanupError                   string    `json:"cleanupError,omitempty"`
	WorktreePath                   string    `json:"worktreePath,omitempty"`
	Branch                         string    `json:"branch,omitempty"`
	Base                           string    `json:"base,omitempty"`
	Head                           string    `json:"head,omitempty"`
	CheckoutCreated                bool      `json:"checkoutCreated"`
	BindingCommitted               bool      `json:"bindingCommitted"`
	RequiresLocalDisposal          bool      `json:"requiresLocalDisposal"`
	RequiresRegistrationResolution bool      `json:"requiresRegistrationResolution"`
	RecommendedCleanup             string    `json:"recommendedCleanup"`
	AbortedAt                      time.Time `json:"abortedAt"`
}

// RecordChildLaunchAbort durably fences an unstarted child session whose launch aborted after
// worktree creation, persisting resource attribution and the local-disposal obligation both in
// Core-owned session metadata ($.subagent.launchAbort) and in a prune-protected checkpoint.
// The caller holds the child session's run lock. A child that already started is refused with
// ErrSessionStarted; $.runtime and run_epoch are never modified.
func (s *Store) RecordChildLaunchAbort(ctx context.Context, record ChildLaunchAbort) error {
	if err := checkID("child session id", record.SessionID); err != nil {
		return err
	}
	if err := checkID("parent session id", record.ParentSessionID); err != nil {
		return err
	}
	switch record.Stage {
	case ChildLaunchAbortStageProvisionBinding, ChildLaunchAbortStageFirstRunRefused:
	default:
		return invalid("unknown child launch abort stage %q", record.Stage)
	}
	record.Cause = boundLaunchAbortText(record.Cause)
	record.CleanupError = boundLaunchAbortText(record.CleanupError)
	if record.AbortedAt.IsZero() {
		record.AbortedAt = time.Now().UTC()
	} else {
		record.AbortedAt = record.AbortedAt.UTC()
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		var status string
		var runEpoch int64
		var hasStart, hasRequests bool
		var related string
		err := conn.QueryRowContext(ctx, `SELECT status, run_epoch,
			EXISTS(SELECT 1 FROM session_checkpoints WHERE session_id = s.id AND reason = 'agent.start'),
			EXISTS(SELECT 1 FROM request_envelopes WHERE session_id = s.id),
			COALESCE((SELECT parent_session_id FROM session_relations WHERE child_session_id = s.id), '')
			FROM sessions s WHERE s.id = ?`, record.SessionID).Scan(&status, &runEpoch, &hasStart, &hasRequests, &related)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "created" || runEpoch != 0 || hasStart || hasRequests {
			return fmt.Errorf("%w: %s", ErrSessionStarted, record.SessionID)
		}
		if related != record.ParentSessionID {
			return ErrOrphanChild
		}
		ts := record.AbortedAt.Format(time.RFC3339Nano)
		if _, err := conn.ExecContext(ctx, `
UPDATE sessions
SET metadata_json = CASE
	WHEN json_type(metadata_json, '$.subagent') = 'object'
		THEN json_set(metadata_json, '$.subagent.launchAbort', json(?))
	ELSE json_set(metadata_json, '$.subagent', json_object('parentSessionId', ?, 'launchAbort', json(?)))
END,
updated_at = ?
WHERE id = ?`, string(raw), record.ParentSessionID, string(raw), ts, record.SessionID); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `
INSERT INTO session_checkpoints(session_id, seq, at, reason, json)
VALUES(?, (SELECT COALESCE(MAX(seq), -1) + 1 FROM session_checkpoints WHERE session_id = ?), ?, ?, ?)`,
			record.SessionID, record.SessionID, ts, CheckpointChildLaunchAborted, string(raw)); err != nil {
			return err
		}
		return pruneCheckpoints(ctx, conn, record.SessionID)
	})
}

// ChildLaunchAbort returns the durable launch-abort recovery obligation for sessionID,
// or nil when the session does not carry one.
func (s *Store) ChildLaunchAbort(ctx context.Context, sessionID string) (*ChildLaunchAbort, error) {
	if err := checkID("session id", sessionID); err != nil {
		return nil, err
	}
	var metaRaw, cpRaw string
	err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(json_extract(s.metadata_json, '$.subagent.launchAbort'), ''),
		COALESCE((SELECT json FROM session_checkpoints WHERE session_id = s.id AND reason = ? ORDER BY seq DESC LIMIT 1), '')
		FROM sessions s WHERE s.id = ?`, CheckpointChildLaunchAborted, sessionID).Scan(&metaRaw, &cpRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	raw := metaRaw
	if raw == "" {
		raw = cpRaw
	}
	if raw == "" {
		return nil, nil
	}
	var rec ChildLaunchAbort
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, fmt.Errorf("decode child launch abort record: %w", err)
	}
	return &rec, nil
}

// hasChildLaunchAbort reports whether sessionID carries a durable launch-abort fence in
// either Core-owned metadata or session_checkpoints.
func hasChildLaunchAbort(ctx context.Context, q rowQuerier, id string) (bool, error) {
	var aborted bool
	err := q.QueryRowContext(ctx, `SELECT
		json_type(s.metadata_json, '$.subagent.launchAbort') IS NOT NULL
		OR EXISTS(SELECT 1 FROM session_checkpoints WHERE session_id = s.id AND reason = ?)
		FROM sessions s WHERE s.id = ?`, CheckpointChildLaunchAborted, id).Scan(&aborted)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return aborted, err
}

func boundLaunchAbortText(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLaunchAbortTextBytes {
		return s
	}
	return strings.TrimSpace(s[:maxLaunchAbortTextBytes])
}

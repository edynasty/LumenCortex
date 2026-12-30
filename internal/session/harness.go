package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/diag"
	"github.com/edynasty/LumenCortex/protocol"
)

// HarnessSetting is a confirmed option, not a peer-provided catalog entry.
type HarnessSetting struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// HarnessBinding is Core's session-level executor identity. Paths belong to the
// initial user message; later turns supply their own, never a replay of these.
type HarnessBinding struct {
	Harness  string
	RemoteID string
	Paths    []string
	Settings []HarnessSetting // replay in confirmation order, never via host metadata
}

func (b HarnessBinding) valid() bool {
	if b.Harness == "lcx" {
		return b.RemoteID == "" && len(b.Paths) == 0 && len(b.Settings) == 0
	}
	if !config.ValidExternalHarnessID(b.Harness) {
		return false
	}
	for _, path := range b.Paths {
		if path == "" || !utf8.ValidString(path) {
			return false
		}
	}
	if b.RemoteID == "" {
		return len(b.Settings) == 0
	}
	return validRemoteID(b.RemoteID) && validHarnessSettings(b.Settings)
}

func validHarnessSettings(settings []HarnessSetting) bool {
	if len(settings) > 64 {
		return false
	}
	seen := make(map[string]struct{}, len(settings))
	for _, option := range settings {
		for _, field := range [...]string{option.ID, option.Value} {
			if len(field) > 1024 || !validRemoteID(field) || diag.MaskSecrets(field) != field {
				return false
			}
		}
		if _, duplicate := seen[option.ID]; duplicate || diag.IsSecretKey(option.ID) {
			return false
		}
		seen[option.ID] = struct{}{}
	}
	return true
}

// SessionHarness is the narrow source check for context and history readers.
func (s *Store) SessionHarness(ctx context.Context, id string) (string, error) {
	return sessionHarness(ctx, s.db, id)
}

func sessionHarness(ctx context.Context, q rowQuerier, id string) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, `SELECT harness FROM sessions WHERE id=?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

func (start *RunStart) validExternalStart(status string, epoch int64) bool {
	switch status {
	case "created", "interrupted", "completed", "failed":
	default:
		return false
	}
	// The first user row may already exist. Never implicitly retry a prompt
	// whose outcome belongs to a previous (possibly interrupted) run.
	if start.Input == nil {
		if epoch != 0 {
			return false
		}
	} else if start.Input.Role != "user" || start.Input.Origin != "" {
		return false
	}
	return start.RunID != "" && start.Provider == nil && start.Model == nil && start.ModelRef == nil && start.AgentID == nil &&
		start.TaskState == nil && len(start.Results)+len(start.Notices)+len(start.NoticeSources) == 0 &&
		start.RetryLimit == nil && start.Recovery == nil && start.WorktreeDigest == "" && start.TaskLeaseTransfer == nil
}

func validRemoteID(id string) bool {
	return len(id) <= 4096 && strings.TrimSpace(id) != "" && utf8.ValidString(id) && strings.IndexFunc(id, unicode.IsControl) < 0
}

// externalOwner matches both the running epoch and its retained start record.
// The caller holds BEGIN IMMEDIATE until binding or settlement has committed.
func externalOwner(ctx context.Context, conn *sql.Conn, owner RunOwner) (string, error) {
	if owner.RunID == "" || owner.Epoch <= 0 {
		return "", ErrRunSuperseded
	}
	var remoteID string
	err := conn.QueryRowContext(ctx, `SELECT COALESCE(s.harness_remote_id,'')
		FROM sessions s JOIN session_checkpoints c ON c.session_id=s.id AND c.seq=(
			SELECT MAX(seq) FROM session_checkpoints WHERE session_id=s.id AND reason='agent.start')
		WHERE s.id=? AND s.status='running' AND s.current_run_id=? AND s.run_epoch=?
		AND json_extract(c.json,'$.runId')=s.current_run_id
		AND s.harness <> 'lcx'
		AND json_extract(c.json,'$.harness')=s.harness`, owner.SessionID, owner.RunID, owner.Epoch).Scan(&remoteID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrRunSuperseded
	}
	return remoteID, err
}

// BindHarness is called after session/new or session/load, before the prompt.
// A subsequent run can confirm, but never replace, the remote conversation.
// A nonempty settings slice replaces the full confirmed snapshot. No confirmation
// leaves the previous snapshot intact, including any read-only mode.
func (s *Store) BindHarness(ctx context.Context, owner RunOwner, remoteID string, settings []HarnessSetting) error {
	if !validRemoteID(remoteID) || diag.MaskSecrets(remoteID) != remoteID || !validHarnessSettings(settings) {
		return ErrInvalid
	}
	var snapshot any
	if len(settings) > 0 {
		raw, err := json.Marshal(settings)
		if err != nil {
			return err
		}
		snapshot = string(raw)
	}
	return s.writeTx(ctx, func(conn *sql.Conn) error {
		bound, err := externalOwner(ctx, conn, owner)
		if err != nil {
			return err
		}
		if _, fenced, err := sessionFence(ctx, conn, owner.SessionID); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		if err := checkDispatchOwner(ctx, conn, owner.SessionID, &owner); err != nil {
			return err
		}
		if bound != "" {
			if bound != remoteID {
				return ErrRunAdmission
			}
			if snapshot == nil {
				return ctx.Err()
			}
		}
		if err := updateOne(ctx, conn, `UPDATE sessions SET harness_remote_id=?,
			harness_settings_json=COALESCE(?, harness_settings_json), updated_at=? WHERE id=?`,
			[]any{remoteID, snapshot, now(), owner.SessionID}); err != nil {
			return err
		}
		return ctx.Err()
	})
}

// FinishHarness atomically accepts one end-of-turn answer or records a body-free
// failure. A revoked session can still be stopped but never publish an answer.
// No model envelope, native source extraction or second event log is involved.
func (s *Store) FinishHarness(ctx context.Context, owner RunOwner, status, kind, text, thought string) (int64, error) {
	var raw []byte
	switch status {
	case "completed":
		if kind != "" || strings.TrimSpace(text) == "" || !utf8.ValidString(text) || len(thought) > MaxDisplayThoughtBytes || !utf8.ValidString(thought) {
			return -1, ErrInvalid
		}
		var err error
		raw, err = json.Marshal(protocol.Message{Role: "assistant", Content: text})
		if err != nil {
			return -1, err
		}
	case "interrupted":
		if kind != "cancelled" && kind != "deadline" {
			return -1, ErrInvalid
		}
	case "failed":
		switch kind {
		case "missing", "untrusted", "auth_required", "setup_required", "protocol_error", "output_limit", "refusal", "resume_unsupported", "fenced":
		default:
			return -1, ErrInvalid
		}
	default:
		return -1, ErrInvalidTransition
	}
	seq := int64(-1)
	err := s.writeTx(ctx, func(conn *sql.Conn) error {
		remoteID, err := externalOwner(ctx, conn, owner)
		if err != nil {
			return err
		}
		var final, cause any
		if status == "completed" {
			if err := checkDispatchOwner(ctx, conn, owner.SessionID, &owner); err != nil {
				return err
			}
			if _, fenced, err := sessionFence(ctx, conn, owner.SessionID); err != nil {
				return err
			} else if fenced {
				return ErrFenced
			}
			if remoteID == "" {
				return ErrRunAdmission
			}
			seq, err = appendMessageRow(ctx, conn, owner.SessionID, "assistant", raw, thought)
			if err != nil {
				return err
			}
			final = text
		} else {
			body, err := json.Marshal(map[string]string{"kind": kind, "message": "external harness " + status, "at": now()})
			if err != nil {
				return err
			}
			cause = string(body)
		}
		if err := updateOne(ctx, conn, `UPDATE sessions SET status=?, final=?, error_json=?, updated_at=? WHERE id=?`,
			[]any{status, final, cause, now(), owner.SessionID}); err != nil {
			return err
		}
		// Like BeginRun, check cancellation immediately before the non-cancellable COMMIT.
		return ctx.Err()
	})
	if err != nil {
		return -1, err
	}
	return seq, nil
}

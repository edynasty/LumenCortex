package runtime

import (
	"context"
	"encoding/json"
	"strings"
)

// SessionUIState is the host's `ui` metadata key. Delegation is the thread's standing grant for
// start_task, as the user set it (ADR-0006 D4): it is presentation state only. A host passes it in
// AgentOptions.Delegation at each Start, and the Start, not this key, is what Core enforces; a change
// never reaches a run or an execution child that already exists.
type SessionUIState struct {
	Title      string `json:"title,omitempty"`
	Pinned     bool   `json:"pinned,omitempty"`
	Archived   bool   `json:"archived,omitempty"`
	Delegation string `json:"delegation,omitempty"`
}

type SessionUIPatch struct {
	Title    *string `json:"title,omitempty"`
	Pinned   *bool   `json:"pinned,omitempty"`
	Archived *bool   `json:"archived,omitempty"`
	// Delegation: "" or none, propose, isolated; any other value is refused before anything is written.
	Delegation *string `json:"delegation,omitempty"`
}

// PatchHostPresentation applies an authorized presentation patch without changing delegation.
// Setting archived holds the same per-session lock as Start until the patch is durable. This
// serializes with other Engines too, without treating a dead process's stale status as activity.
func (e *Engine) PatchHostPresentation(ctx context.Context, sessionID string, title *string, pinned, archived *bool) error {
	if archived != nil && *archived {
		lock, err := e.acquireRun(ctx, sessionID)
		if err != nil {
			return err
		}
		defer lock.Release()
	}
	patch := buildSessionUIPatch(SessionUIPatch{Title: title, Pinned: pinned, Archived: archived}, "")
	if len(patch) == 0 {
		current, err := e.store.Get(ctx, sessionID)
		if err != nil {
			return err
		}
		return checkSessionMetadataObject(current.Metadata)
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	return e.store.PatchSessionPresentation(ctx, sessionID, raw)
}

// UpdateSessionUI applies a field-level atomic merge patch to $.ui (V12-01), preserving untouched
// fields and unknown keys under $.ui without a whole-object read-modify-replace race.
func (e *Engine) UpdateSessionUI(ctx context.Context, sessionID string, patch SessionUIPatch) (SessionInfo, error) {
	var delegation string
	if patch.Delegation != nil {
		var err error
		if delegation, err = normalizeDelegation(strings.TrimSpace(*patch.Delegation)); err != nil {
			return SessionInfo{}, err
		}
	}
	fields := buildSessionUIPatch(patch, delegation)
	if len(fields) == 0 {
		current, err := e.store.Get(ctx, sessionID)
		if err != nil {
			return SessionInfo{}, err
		}
		if err := checkSessionMetadataObject(current.Metadata); err != nil {
			return SessionInfo{}, err
		}
		_, info, err := e.Session(ctx, sessionID)
		return info, err
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return SessionInfo{}, err
	}
	if err := e.store.PatchSessionUI(ctx, sessionID, raw); err != nil {
		return SessionInfo{}, err
	}
	_, info, err := e.Session(ctx, sessionID)
	return info, err
}

func buildSessionUIPatch(patch SessionUIPatch, normalizedDelegation string) map[string]any {
	fields := make(map[string]any, 4)
	if patch.Title != nil {
		if t := strings.TrimSpace(*patch.Title); t == "" {
			fields["title"] = nil
		} else {
			fields["title"] = t
		}
	}
	if patch.Pinned != nil {
		if !*patch.Pinned {
			fields["pinned"] = nil
		} else {
			fields["pinned"] = true
		}
	}
	if patch.Archived != nil {
		if !*patch.Archived {
			fields["archived"] = nil
		} else {
			fields["archived"] = true
		}
	}
	if patch.Delegation != nil {
		// none is the default and is removed from $.ui.
		if normalizedDelegation == "" || normalizedDelegation == DelegationNone {
			fields["delegation"] = nil
		} else {
			fields["delegation"] = normalizedDelegation
		}
	}
	return fields
}

func checkSessionMetadataObject(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object)
}

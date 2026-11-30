package session

import (
	"context"
	"database/sql"
	"errors"

	"github.com/edynasty/LumenCortex/config"
)

const (
	ChildEffortHost        = "host_lock"
	ChildEffortSuggestion  = "caller_suggestion"
	ChildEffortProfile     = "child_profile"
	ChildEffortParent      = "parent_request"
	ChildEffortUnspecified = "unspecified"
)

// ChildEffortPolicy is the original reservation's selection, not evidence that a request was sent.
// Actual model, selected level and wire encoding belong to the corresponding request envelope.
type ChildEffortPolicy struct {
	Source    string        `json:"source"`
	Requested config.Effort `json:"requested"`
	Ceiling   config.Effort `json:"ceiling"`
}

func validChildSource(source string, requested config.Effort) bool {
	switch source {
	case ChildEffortHost, ChildEffortSuggestion:
		return requested.IsLevel()
	case ChildEffortProfile:
		return requested.IsLevel() || requested == config.EffortAuto
	case ChildEffortParent:
		return requested == "" || requested.IsLevel()
	case ChildEffortUnspecified:
		return requested == ""
	default:
		return false
	}
}

func (p ChildEffortPolicy) valid(target config.Effort) bool {
	if !p.Ceiling.IsLevel() || !validChildSource(p.Source, p.Requested) {
		return false
	}
	if p.Source == ChildEffortHost && target != p.Requested {
		return false
	}
	if target == config.EffortAuto {
		return p.Requested == target
	}
	if target == "" {
		return p.Requested == ""
	}
	return target.IsLevel() && config.MinEffort(target, p.Ceiling) == target && config.MinEffort(target, p.Requested) == target
}

// LastMainRequest returns the latest admitted main request that cannot be proved unsent.
// In particular an unknown request is not silently skipped in favor of an earlier answer.
func (s *Store) LastMainRequest(ctx context.Context, id string) (*RequestEnvelope, error) {
	var requestID string
	err := s.db.QueryRowContext(ctx, `SELECT request_id FROM request_envelopes WHERE session_id=? AND purpose='main' AND state!='failed' ORDER BY rowid DESC LIMIT 1`, id).Scan(&requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r, err := s.Request(ctx, requestID)
	return &r, err
}

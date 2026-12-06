package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/protocol"
)

func actionDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// canonicalOriginAction reads only the already-answered tool call bound to the
// origin execution. It does not infer executed arguments from summary prose.
func canonicalOriginAction(ctx context.Context, q rowQuerier, origin knowledge.SourceRef, step knowledge.ExperienceStep) (string, map[string]any, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT m.json FROM request_envelopes r JOIN session_messages m ON m.session_id=r.session_id AND m.seq=r.answered_seq WHERE r.session_id=? AND r.run_id=? AND r.request_id=?`, origin.SessionID, origin.RunID, step.RequestID).Scan(&raw)
	if err != nil {
		return "", nil, err
	}
	var message protocol.Message
	if err := json.Unmarshal([]byte(raw), &message); err != nil {
		return "", nil, err
	}
	canonical := func(name string, args json.RawMessage) (string, map[string]any, bool) {
		var obj map[string]any
		if name != step.Tool || json.Unmarshal(args, &obj) != nil {
			return "", nil, false
		}
		encoded, err := json.Marshal(obj)
		if err != nil {
			return "", nil, false
		}
		if actionDigest(args) != step.ArgsDigest && actionDigest(encoded) != step.ArgsDigest {
			return "", nil, false
		}
		return actionDigest(encoded), obj, true
	}
	for _, call := range message.ToolCalls {
		if digest, obj, ok := canonical(call.Name, call.Arguments); ok {
			return digest, obj, nil
		}
		if call.Name == "apply_experience" {
			var nested struct {
				Actions []struct {
					Tool      string          `json:"tool"`
					Arguments json.RawMessage `json:"arguments"`
				} `json:"actions"`
			}
			if json.Unmarshal(call.Arguments, &nested) != nil {
				continue
			}
			for _, action := range nested.Actions {
				if digest, obj, ok := canonical(action.Tool, action.Arguments); ok {
					return digest, obj, nil
				}
			}
		}
	}
	return "", nil, ErrNotQualified
}

// ExperienceOriginExecutionEligibility evaluates the unified execution-eligibility policy
// against the stored origin trace and, when foreground-only shell actions are present, checks
// the origin's answered arguments so recall/adoption report the exact same eligibility as apply.
func (s *Store) ExperienceOriginExecutionEligibility(ctx context.Context, x *knowledge.Experience) (string, string, error) {
	if x == nil {
		return knowledge.ExperienceEligibilityObservationOnly, "no_observed_steps", nil
	}
	mode, reason := x.ExecutionEligibility()
	if mode != knowledge.ExperienceEligibilityExactReplay {
		return mode, reason, nil
	}
	needsShellCheck := false
	for _, step := range x.Origin.Trace.Steps {
		if step.Tool == protocol.ToolBash {
			needsShellCheck = true
			break
		}
	}
	if !needsShellCheck {
		return mode, reason, nil
	}
	err := s.readCognition(ctx, func(conn *sql.Conn) error {
		for _, step := range x.Origin.Trace.Steps {
			if step.Tool != protocol.ToolBash {
				continue
			}
			_, obj, err := canonicalOriginAction(ctx, conn, x.Origin.Source, step)
			if err != nil {
				return err
			}
			if ok, r := knowledge.ExperienceActionReplayEligible(step.Tool, obj); !ok {
				mode, reason = knowledge.ExperienceEligibilityObservationOnly, r
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return knowledge.ExperienceEligibilityObservationOnly, "origin_action_unverified", nil
	}
	return mode, reason, nil
}

func matchExperienceActions(ctx context.Context, q rowQuerier, x *knowledge.Experience, actions []knowledge.AppliedAction) error {
	if mode, _ := x.ExecutionEligibility(); mode != knowledge.ExperienceEligibilityExactReplay {
		return ErrNotQualified
	}
	steps := x.Origin.Trace.Steps
	if len(steps) != len(actions) || len(steps) == 0 || len(steps) > knowledge.MaxExperienceReplaySteps {
		return invalid("application must match the origin's complete action sequence")
	}
	for i, step := range steps {
		if step.Outcome != "completed" && step.Outcome != "failed" {
			return ErrNotQualified
		}
		// Another tool at this position is the consumer's substitution, not an unqualified origin.
		if step.Tool != actions[i].Tool {
			return invalid("application action differs from the observed procedure")
		}
		digest, obj, err := canonicalOriginAction(ctx, q, x.Origin.Source, step)
		if err != nil {
			return err
		}
		if ok, _ := knowledge.ExperienceActionReplayEligible(step.Tool, obj); !ok {
			return ErrNotQualified
		}
		if digest != actions[i].ArgsDigest {
			return invalid("application action differs from the observed procedure")
		}
	}
	return nil
}

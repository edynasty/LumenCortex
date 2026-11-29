package runtime

import (
	"context"

	"github.com/edynasty/LumenCortex/internal/session"
)

// childSpawnRef is the admitted parent execution a child creation names. An agent-admitted parent must carry a matching
// reference from Core's dispatch; a host-internal route carries none and claims none.
func childSpawnRef(ctx context.Context, parentID string, opts AgentOptions) (*session.SpawnRef, error) {
	if opts.admission == nil {
		return nil, nil
	}
	ref, ok := session.SpawnRefFrom(ctx)
	if !ok || ref.ParentRunID == "" || ref.ParentEpoch <= 0 || ref.ToolCallID == "" || ref.ExecutionID == "" ||
		opts.admission.SessionID != parentID || ref.ParentRunID != opts.admission.RunID {
		return nil, session.ErrRunAdmission
	}
	return &ref, nil
}

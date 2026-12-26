package acp

import (
	"context"
	"encoding/json"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// Interactive jobs can outlive their prompt. Watch only this binding's
// authorized, live hints, never synthesize an assistant message or replay them.
func (s *server) watchLeaseHints(e *lcx.Engine, b *binding) {
	ctx, cancel := context.WithCancel(context.Background())
	events, release, err := e.SubscribeRuntimeEventsFiltered(ctx, b.id, "job.lease_expiring", 16)
	if err != nil {
		cancel()
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer release()
		for event := range events {
			var hint struct {
				JobID      string `json:"jobId"`
				DecisionBy int64  `json:"decisionBy"`
			}
			if event.SessionID != b.id || event.Type != "job.lease_expiring" || json.Unmarshal(event.Data, &hint) != nil || hint.JobID == "" || hint.DecisionBy <= 0 {
				continue
			}
			s.updateContext(ctx, b.id, map[string]any{
				"sessionUpdate": "session_info_update",
				"_meta":         map[string]any{"lumencortex/leaseExpiring": hint},
			})
		}
	}()
	b.stopLeaseHints = func() {
		cancel()
		<-done // no late writes to a replacement binding or the closed RPC pipe
	}
}

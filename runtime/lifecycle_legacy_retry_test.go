package runtime

import (
	"context"
	"testing"
)

func TestLegacyManualPauseResumesWithoutMintingRecovery(t *testing.T) {
	ctx := context.Background()
	e := openEngineAt(t, t.TempDir())
	h, err := e.NewSession(ctx, SessionOptions{Goal: "resume an existing, paused conversation"})
	if err != nil {
		t.Fatal(err)
	}
	// Precisely the state of a pre-20 Run after upgrade: a known pause before the next initial send.
	faultSQL(t, e, `UPDATE sessions SET status='interrupted', run_epoch=1, current_run_id='legacy-run',
		error_json='{"kind":"paused"}' WHERE id='`+h.ID+`'`)
	p := &executionRetryProvider{}
	result, err := e.runAgentWith(ctx, h.ID, p, AgentOptions{})
	row, readErr := e.store.Get(ctx, h.ID)
	if err != nil || readErr != nil || result.Status != "completed" || p.requests != 1 || len(envelopeRows(t, e, h.ID)) != 1 ||
		row.Retry == nil || row.Retry.Used != 0 || row.Retry.Limit != 0 {
		t.Fatalf("manual pause became an availability outage: status=%s calls=%d contract=%+v err=%v read=%v",
			result.Status, p.requests, row.Retry, err, readErr)
	}
}

package runtime

import (
	"context"
	"testing"
)

// The real machine stop of a cancelled run is the same case: an upgraded session with no recorded counts resumes once
// without a minted recovery allowance.
func TestLegacyCancelledStopResumesWithoutMintingRecovery(t *testing.T) {
	ctx := context.Background()
	e := openEngineAt(t, t.TempDir())
	h, err := e.NewSession(ctx, SessionOptions{Goal: "resume a cancelled conversation"})
	if err != nil {
		t.Fatal(err)
	}
	faultSQL(t, e, `UPDATE sessions SET status='interrupted', run_epoch=1, current_run_id='legacy-run',
		error_json='{"kind":"cancelled"}' WHERE id='`+h.ID+`'`)
	p := &executionRetryProvider{}
	result, err := e.runAgentWith(ctx, h.ID, p, AgentOptions{})
	row, readErr := e.store.Get(ctx, h.ID)
	if err != nil || readErr != nil || result.Status != "completed" || p.requests != 1 || len(envelopeRows(t, e, h.ID)) != 1 ||
		row.Retry == nil || row.Retry.Used != 0 || row.Retry.Limit != 0 {
		t.Fatalf("cancelled stop became an availability outage: status=%s calls=%d contract=%+v err=%v read=%v",
			result.Status, p.requests, row.Retry, err, readErr)
	}
}

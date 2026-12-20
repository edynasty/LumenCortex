package backend

import (
	"context"
	"strings"
	"testing"

	lcx "github.com/edynasty/LumenCortex/runtime"
)

// SR-08: top-level ControlHub retry refusal must not falsely claim that thread retry preserves the
// original run's limits; it must honestly direct the user to continue a new turn with current settings
// while causing zero side effects.
func TestSR08_TopLevelHubRetryRefusalIsHonest(t *testing.T) {
	r := openRuntime(t, canonicalDir(t))
	trustOpen(t, r)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "honest hub retry refusal")
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := r.ControlHub(ctx, HubCommand{
		SessionID: session.ID,
		CommandID: "sr08-retry",
		Verb:      lcx.HubVerbRetry,
	})
	if err != nil {
		t.Fatalf("ControlHub retry returned error: %v", err)
	}
	if outcome.Status != lcx.HubRejected || outcome.Code != HubOutcomeRetryInThread {
		t.Fatalf("outcome = %+v, want rejected %s", outcome, HubOutcomeRetryInThread)
	}
	if strings.Contains(strings.ToLower(outcome.Error), "keeps the run's limits") {
		t.Fatalf("refusal falsely claims original limits are preserved: %q", outcome.Error)
	}
	if !strings.Contains(strings.ToLower(outcome.Error), "current") {
		t.Fatalf("refusal does not disclose continuing with current settings: %q", outcome.Error)
	}
}

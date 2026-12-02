package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

// A Start whose answer is lost after Core admitted it is reconciled from the command receipt of the
// same namespace and id: the page gets the admitted run, the intent is sent once and the run happens
// once. A Start whose answer is lost before it reached Core has no receipt: the outcome is unknown
// (never "started", never sent again), and nothing ran.
func TestStartLostAnswerReconcilesFromTheReceipt(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		replyText(w, "done")
	}))
	defer server.Close()
	writeTestCatalog(t, useConfigDir(t), server.URL+"/v1", "test/a")
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	lost := errors.New("connection reset after the request was written")

	var sent atomic.Int32
	r.host.startIntentHook = func(ctx context.Context, req hostapi.StartIntentRequest) (hostapi.CommandReceipt, error) {
		sent.Add(1)
		if _, err := r.host.client.StartIntent(ctx, req); err != nil {
			t.Errorf("the real intent failed: %v", err)
		}
		return hostapi.CommandReceipt{}, lost
	}
	admitted, err := r.CreateSession(ctx, "an admitted Start whose answer is lost")
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.StartAgent(ctx, admitted.ID, AgentConfig{Policy: "workspace", MaxSteps: 4})
	if err != nil || out.RunID == "" || out.SessionID != admitted.ID {
		t.Fatalf("a lost answer of an admitted Start = %+v, %v; want the admitted run from the receipt", out, err)
	}
	waitIdle(t, r, ctx)
	if sent.Load() != 1 || requests.Load() != 1 {
		t.Fatalf("the intent was sent %d times and the model asked %d times; want once each", sent.Load(), requests.Load())
	}

	r.host.startIntentHook = func(context.Context, hostapi.StartIntentRequest) (hostapi.CommandReceipt, error) {
		sent.Add(1)
		return hostapi.CommandReceipt{}, lost
	}
	never, err := r.CreateSession(ctx, "a Start that never reached Core")
	if err != nil {
		t.Fatal(err)
	}
	out, err = r.StartAgent(ctx, never.ID, AgentConfig{Policy: "workspace", MaxSteps: 4})
	var unknown *StartOutcomeUnknown
	if !errors.As(err, &unknown) || out.RunID != "" {
		t.Fatalf("a Start with no receipt = %+v, %v; want StartOutcomeUnknown", out, err)
	}
	waitIdle(t, r, ctx)
	if sent.Load() != 2 || requests.Load() != 1 {
		t.Fatalf("after the unreached Start: sent %d, model asked %d; want 2 and 1 (nothing re-sent, nothing ran)", sent.Load(), requests.Load())
	}
	row, err := r.GetSession(ctx, never.ID)
	if err != nil || row.Status == "running" || row.Status == "completed" {
		t.Fatalf("the unreached Start's session: %+v, %v", row, err)
	}
}

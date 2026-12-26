//go:build !windows

package host_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
)

func TestJobLeaseHintIsScopedAndNeverPoisonsHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	h := newHarness(t, &scripted{fn: func(_ context.Context, step int64, _ protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if step == 1 {
			return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", ToolCalls: []protocol.ToolCall{{
				ID: "start", Name: "bash", Arguments: json.RawMessage(`{"command":"echo PRIVATE; sleep 60","mode":"background"}`),
			}}}}, nil
		}
		return protocol.ProviderResponse{Message: protocol.Message{Role: "assistant", Content: "started"}}, nil
	}}, harnessOptions{trusted: true})
	dir := must[string](t)(config.GlobalDir())
	path := filepath.Join(dir, config.FileName)
	cfg := must[[]byte](t)(os.ReadFile(path))
	cfg = append([]byte(`{"title":{"enabled":false},"execution":{"leaseSeconds":1,"watchdog":{"enabled":false}},`), cfg[1:]...)
	if err := os.WriteFile(path, cfg, 0600); err != nil {
		t.Fatal(err)
	}
	s := h.session("submit a command")
	scope := h.client.Session(s.SessionID)
	const kind = "job.lease_expiring"
	sub := must[*hostclient.ScopedSubscription](t)(h.client.SubscribeEventsScoped(ctx, hostapi.SubscribeEventsScopedRequest{Scope: scope, Type: kind}))
	defer sub.Close()
	must[hostapi.ScopedStreamOpen](t)(sub.Open(ctx))
	// Bound the stream read, not the command: an explicit run deadline makes it non-renewable.
	must[runtime.AgentResult](t)(h.engine.RunAgent(t.Context(), s.SessionID, runtime.AgentOptions{Interactive: true, Policy: config.PolicyFull}))
	item := must[hostapi.ScopedStreamItem](t)(sub.Next(ctx))
	v := item.Event
	var hint struct {
		JobID      string
		DecisionBy int64
	}
	if v == nil || v.Type != kind || v.SessionID != s.SessionID || v.Cursor != "" || v.Reliability != hostapi.ReliabilityLive ||
		json.Unmarshal(v.Data, &hint) != nil || hint.DecisionBy <= time.Now().Unix() || strings.Contains(string(v.Data), "PRIVATE") {
		t.Fatalf("invalid or unsafe advisory: %+v", v)
	}
	// Even the previous minor client (which doesn't recognize this type) must stay writable.
	legacy := hostclient.NewTracker(func(string) bool { return false })
	if legacy.ObserveScopedStream(item) != hostclient.ActionHint || legacy.ReadOnly() {
		t.Fatal("live lease notice invalidated a legacy client")
	}
	must[hostapi.JobView](t)(h.client.CancelJob(ctx, hostapi.JobRequest{Scope: scope, JobID: hint.JobID}))
	page := must[hostapi.EventsHistoryPage](t)(h.client.EventsHistory(ctx, hostapi.EventsHistoryRequest{Scope: scope, Type: kind}))
	if len(page.Events) != 0 {
		t.Fatalf("expired decisions must not replay: %+v", page.Events)
	}
}

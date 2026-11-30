package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

type parentEffortProbe struct {
	spawnToolProvider
	sent chan string
}

func (*parentEffortProbe) EffortEncoding(s string) string { return fixtureNamedEffort(s) }

func (p *parentEffortProbe) Complete(ctx context.Context, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
	select {
	case p.sent <- req.ReasoningEffort:
	default:
	}
	return p.spawnToolProvider.Complete(ctx, req)
}

func TestChildWithoutProfileEffortUsesParentsResolvedLevel(t *testing.T) {
	useGlobalConfig(t, `{"model":"test/a","agents":{"explore":{"models":[{"model":"test/b"}]}},
	"providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{
	"a":{"modelID":"a","reasoning":{"format":"reasoning-effort","efforts":["low","high"]}},
	"b":{"modelID":"b","reasoning":{"format":"reasoning-effort","efforts":["low","high"]}}}}}}`)
	e := openTestEngine(t)
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := &parentEffortProbe{sent: make(chan string, 8)}
	child := &recordingProvider{final: "checked"}
	bindRef(e, "a", p)
	bindRef(e, "b", child)
	parent := newTestSession(t, e, "delegate the inspection")
	_, err = s.Start(context.Background(), parent.ID, AgentOptions{Effort: "high", MaxSteps: 5, Policy: "full"})
	if err != nil {
		t.Fatal(err)
	}
	waitUntilIdle(t, s, parent.ID, 10*time.Second)
	select {
	case v := <-p.sent:
		if v != "high" {
			t.Fatalf("parent setup sent %q, want high", v)
		}
	default:
		t.Fatal("no parent request")
	}
	if len(child.requests) == 0 {
		t.Fatal("no worker request")
	}
	if got := child.requests[0].ReasoningEffort; got != "high" {
		t.Fatalf("a child without its own effort lost the parent's resolved level: sent %q, parent sent high", got)
	}
}

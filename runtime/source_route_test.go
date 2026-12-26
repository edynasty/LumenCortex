package runtime

import (
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

func TestSourceRouteIsPerRunAndInheritedBySpawn(t *testing.T) {
	useGlobalConfig(t, modelConfig(`"sources":{"base":{"model":"test/a"},"team":{"model":"test/b","failover":["test/a"],"agentModels":{"explore":[{"model":"test/c"}]}}},"activeSource":"base"`))
	e := openTestEngine(t)
	for _, id := range []string{"a", "b", "c"} {
		bindRef(e, id, &answering{final: id})
	}
	h := newTestSession(t, e, "first")
	if got := run(t, e, h.ID, AgentOptions{Interactive: true}); got.Final != "a" {
		t.Fatalf("active source: %+v", got)
	}
	if got := run(t, e, h.ID, AgentOptions{Interactive: true, Source: "team", Input: "switch"}); got.Final != "b" {
		t.Fatalf("session source: %+v", got)
	}
	s, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	controller := &subagentController{supervisor: s, parentID: h.ID, parentOpts: AgentOptions{Source: "team"}}
	r, err := controller.Spawn(t.Context(), "inspect", "explore", "")
	if err != nil {
		t.Fatal(err)
	}
	child := r.(SubagentNode).SessionID
	waitUntilIdle(t, s, child, 5*time.Second)
	if got, _ := sessionState(t, e, child); got.ModelRef != "test/c" || got.Status != "completed" {
		t.Fatalf("delegated route: %+v", got)
	}
	other := newTestSession(t, e, "other")
	if got := run(t, e, other.ID, AgentOptions{}); got.Final != "a" {
		t.Fatalf("cross-session profile leak: %+v", got)
	}
	bindRef(e, "b", failing(classed(protocol.ClassAvailability)))
	if got := run(t, e, h.ID, AgentOptions{Interactive: true, Source: "team", Input: "fallback"}); got.Final != "a" {
		t.Fatalf("source failover: %+v", got)
	}
}

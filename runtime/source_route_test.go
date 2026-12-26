package runtime

import (
	"strings"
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

func TestSourceRouteProposalApprovalReusesReservedWorker(t *testing.T) {
	ctx := t.Context()
	catalog := `{"activeSource":"base","sources":{"base":{"agentModels":{"worker":[{"model":"test/b63"}]}},"team":{"agentModels":{"worker":[{"model":"test/b62"}]}}},` + strings.TrimPrefix(boundCatalog("test/b0"), "{")
	useGlobalConfig(t, catalog)
	root, _ := taskRepo(t)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	parent := newParentSession(t, e, &scriptedParent{call: call("propose", "start_task", `{"objective":"CHILD: check the file"}`)})
	if _, err := s.Start(ctx, parent, AgentOptions{Source: "team", Interactive: true, Delegation: DelegationPropose, MaxSteps: 4}); err != nil {
		t.Fatal(err)
	}
	waitInactive(t, s, parent)
	tasks := taskStateOf(t, e, parent).Tasks
	if len(tasks) != 1 || tasks[0].Bounds == nil || tasks[0].Bounds.Source != "team" {
		t.Fatalf("missing proposing source: %+v", tasks)
	}
	id := tasks[0].ID
	// A deleted profile must not silently authorize work under the default route.
	useGlobalConfig(t, boundCatalog("test/b0"))
	if _, err := s.StartProposedTask(ctx, parent, id); err == nil || len(allChildren(t, e, parent)) != 0 {
		t.Fatalf("missing source did not stop approval before reservation: %v", err)
	}
	useGlobalConfig(t, catalog)
	faultSQL(t, e, `CREATE TRIGGER refuse_approval BEFORE INSERT ON session_checkpoints
		WHEN NEW.reason='agent.admission' BEGIN SELECT RAISE(ABORT,'approval interrupted'); END`)
	if _, err := s.StartProposedTask(ctx, parent, id); err == nil || !strings.Contains(err.Error(), "approval interrupted") {
		t.Fatalf("approval did not reach reservation: %v", err)
	}
	faultSQL(t, e, `DROP TRIGGER refuse_approval`)
	children := allChildren(t, e, parent)
	if len(children) != 1 {
		t.Fatalf("reserved children: %+v", children)
	}
	child := children[0].ChildSessionID
	launch, err := e.store.ChildLaunch(ctx, child)
	if err != nil || launch == nil || launch.Source != "team" || launch.Model != "test/b62" {
		t.Fatalf("initial worker reservation: %+v, %v", launch, err)
	}
	s.Close()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	peer, retry := openTaskEngine(t, root)
	defer peer.Close()
	defer retry.Close()
	worker := &workerFake{}
	bindRef(peer, "b62", worker)
	got, err := retry.StartProposedTask(ctx, parent, id)
	if err != nil || got.SessionID != child {
		t.Fatalf("approval retry: %+v, %v", got, err)
	}
	waitInactive(t, retry, child)
	if row, err := peer.store.Get(ctx, child); err != nil || row.ModelRef != "test/b62" || row.Status != "completed" || len(worker.requests) == 0 {
		t.Fatalf("approved worker: model=%q status=%q calls=%d err=%v", row.ModelRef, row.Status, len(worker.requests), err)
	}
}

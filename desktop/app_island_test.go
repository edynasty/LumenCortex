package main

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/desktop/internal/backend"
	"github.com/edynasty/LumenCortex/desktop/internal/update"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// seedGate leaves a thread in workspace that waits for a person's approval, as a workflow run by the
// CLI does. Its only action is done once the gate is approved, so the run that goes on asks no model.
func seedGate(t *testing.T, workspace string) string {
	t.Helper()
	engine, err := lcx.Open(lcx.Options{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	session, err := engine.NewSession(t.Context(), lcx.SessionOptions{Goal: "roll out the release"})
	if err != nil {
		t.Fatal(err)
	}
	const workflow = `{"id":"rollout","facts":{"ready":true},"actions":{"done":{"terminal":true,"completeWhen":{"fact":"ready","equals":true},"gates":[{"id":"ship","type":"human","title":"Approve the rollout","fact":"approved","equals":true}]}}}`
	result, err := engine.RunAgent(t.Context(), session.ID, lcx.AgentOptions{Policy: "read-only", MaxSteps: 2, Workflow: json.RawMessage(workflow)})
	if err != nil || result.Status != "waiting_gate" {
		t.Fatalf("the seeded run: %+v, %v", result, err)
	}
	return session.ID
}

// An approval is given for a thread of a project that is not open, once, and its run goes on.
func TestApproveListedGateLetsTheRunGoOn(t *testing.T) {
	provider := newScriptedProvider(t, "unused")
	baselineHome(t, provider.catalog())
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	id := seedGate(t, first)
	app := baselineApp(t, second)
	projects := recordProjects(app)
	if err := app.ListProjects([]string{second, first}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the approval", func() bool { left, _ := projects.of(first); return left.Gates[id].ID == "ship" })
	if left, _ := projects.of(first); left.Gates[id] != (backend.PendingGate{ID: "ship", Title: "Approve the rollout"}) {
		t.Fatalf("the approval as listed: %+v", left.Gates)
	}
	if _, err := app.ApproveListedGate(first, id, "ship"); !errors.Is(err, errNoRunConfig) {
		t.Fatalf("approved without settings to go on with: %v", err)
	}
	if err := app.ConfigureIsland(IslandConfig{Run: backend.AgentConfig{Policy: "read-only", MaxSteps: 2}}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ApproveListedGate(first, id, "other"); !errors.Is(err, backend.ErrGateNotShown) {
		t.Fatalf("approved a gate nobody showed: %v", err)
	}
	result, err := app.ApproveListedGate(first, id, "ship")
	if err != nil || !result.Started || result.StartError != "" {
		t.Fatalf("ApproveListedGate = %+v, %v", result, err)
	}
	waitFor(t, "the run to end", func() bool {
		left, _ := projects.of(first)
		return len(left.State.ActiveRuns) == 0 && len(left.Gates) == 0 && len(left.State.Sessions) == 1 && left.State.Sessions[0].Status == "completed"
	})
	if _, err := app.ApproveListedGate(first, id, "ship"); !errors.Is(err, backend.ErrGateNotShown) {
		t.Fatalf("approved twice: %v", err)
	}
}

// fakePanel stands for the native side.
type fakePanel struct {
	mu     sync.Mutex
	report func(islandEvent)
	views  []islandView
	closed int
}

func (p *fakePanel) show(raw []byte) {
	var view islandView
	if err := json.Unmarshal(raw, &view); err != nil {
		panic(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.views = append(p.views, view)
}
func (p *fakePanel) look() {}
func (p *fakePanel) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed++
}
func (p *fakePanel) last() islandView {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.views) == 0 {
		return islandView{}
	}
	return p.views[len(p.views)-1]
}

func TestIslandOnlyRoutesVerifiedUpdatesAndVisibleActions(t *testing.T) {
	panel := &fakePanel{}
	opened := make(chan IslandTarget, 4)
	i := &island{state: newIslandState(), open: func(target IslandTarget) { opened <- target }}
	i.state.listed = 0
	i.start = func(report func(islandEvent)) islandPanel { panel.report = report; return panel }
	i.configure(testIslandConfig(), "/none")
	defer i.stop()
	panel.report(islandEvent{Kind: "desk", Desk: &islandDesk{Screens: []islandScreen{notchScreen}}})
	panel.report(islandEvent{Kind: "front"})
	i.softwareUpdate(update.State{Phase: "verifying", Version: "1.2.3", Revision: 3})
	if panel.last().Mode != "" {
		t.Fatal("announced before verification")
	}
	i.softwareUpdate(update.State{Phase: "ready", Version: "1.2.3", Revision: 4})
	if v := panel.last(); v.Mode != "update" || v.Update == nil || v.Update.Title != "LumenCortex 1.2.3 is ready" {
		t.Fatalf("missing update: %+v", v)
	}
	route := func(kind string, want IslandTarget) {
		t.Helper()
		panel.report(islandEvent{Kind: kind})
		select {
		case got := <-opened:
			if got != want {
				t.Fatalf("%s routed to %+v", kind, got)
			}
		case <-time.After(time.Second):
			t.Fatalf("no route for %s", kind)
		}
	}
	route("update", IslandTarget{Action: "update"})
	i.softwareUpdate(update.State{Phase: "error", Revision: 5})
	i.softwareUpdate(update.State{Phase: "ready", Version: "1.2.3", Revision: 4})
	if panel.last().Mode != "" {
		t.Fatal("late update resurrected a discarded package")
	}
	panel.report(islandEvent{Kind: "click"})
	route("new", IslandTarget{Action: "new"})
	route("app", IslandTarget{})
}

// The island over its real clock and lock: an approval runs beside the main thread, its failure reaches
// the row, a row opens its thread, and nothing is drawn or timed after the island is off.
func TestIslandCarriesActionsOutAndLetsGo(t *testing.T) {
	panel := &fakePanel{}
	opened, answer := make(chan IslandTarget, 1), make(chan error)
	i := &island{state: newIslandState(), open: func(target IslandTarget) { opened <- target }}
	i.start = func(report func(islandEvent)) islandPanel { panel.report = report; return panel }
	i.approve = func(islandKey, string) (backend.GateApproval, error) { return backend.GateApproval{}, <-answer }
	i.configure(testIslandConfig(), "/none")
	panel.report(islandEvent{Kind: "desk", Desk: &islandDesk{Screens: []islandScreen{notchScreen}}})
	i.project(backend.ProjectState{Path: "/p", State: backend.WorkspaceState{Sessions: []backend.Session{
		{ID: "a", Title: "Release", Status: "waiting_gate", UpdatedAt: time.Now()},
	}}, Gates: map[string]backend.PendingGate{"a": {ID: "ship", Title: "Approve"}}})
	if panel.last().Mode != "" {
		t.Fatalf("shown while the window is in front: %+v", panel.last())
	}
	panel.report(islandEvent{Kind: "front"})
	panel.report(islandEvent{Kind: "click"})
	if view := panel.last(); view.Mode != "open" || view.Open.Rows[0].Gate != "ship" {
		t.Fatalf("after a click: %+v", view)
	}
	for range 2 { // the second click finds the approval on its way
		panel.report(islandEvent{Kind: "approve", Path: "/p", Session: "a", Gate: "ship"})
	}
	if row := panel.last().Open.Rows[0]; !row.Busy {
		t.Fatalf("an approval on its way: %+v", row)
	}
	answer <- errors.New("the daemon is gone")
	waitFor(t, "the failure on the row", func() bool {
		row := panel.last().Open.Rows[0]
		return row.Bad && !row.Busy && row.Line == "approve failed" && row.Detail == "the daemon is gone" && row.Gate == "ship"
	})
	panel.report(islandEvent{Kind: "open", Path: "/p", Session: "a"})
	if key := <-opened; key != (IslandTarget{Path: "/p", SessionID: "a"}) {
		t.Fatalf("opened %+v", key)
	}

	off := testIslandConfig()
	off.Enabled = false
	i.configure(off, "/none")
	n := len(panel.views)
	panel.report(islandEvent{Kind: "front"})
	i.stop()
	if panel.closed != 1 || i.timer != nil || i.panel != nil || len(panel.views) != n {
		t.Fatalf("closed %d times, timer %v, %d views after it was off", panel.closed, i.timer, len(panel.views)-n)
	}
	i.configure(testIslandConfig(), "/none")
	if i.panel != nil {
		t.Fatal("a closed window started the island again")
	}
}

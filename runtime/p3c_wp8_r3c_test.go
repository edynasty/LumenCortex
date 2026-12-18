package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
)

// TestWP8R313JobsUnavailable proves the WP8 hub marks the view incomplete when the jobs
// projection is unavailable, propagates cancellation from the worker fetch, and refuses
// oversized task state with the typed projection error.
func TestWP8R313JobsUnavailable(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	root, err := e.NewSession(ctx, SessionOptions{Goal: "wp8 r313 jobs"})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewRunSupervisor(e)
	if err != nil {
		t.Fatal(err)
	}
	held := e.jobs
	e.jobs = nil
	ob, err := sup.WP8HubView(ctx, root.ID, true)
	e.jobs = held
	if err != nil {
		t.Fatal(err)
	}
	if !ob.Incomplete {
		t.Fatalf("jobs-unavailable view not incomplete: %+v", ob)
	}
	if len(ob.Agents) == 0 || ob.Agents[0].Jobs != nil {
		t.Fatalf("jobs unexpectedly present: %+v", ob.Agents)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := sup.WP8HubView(canceled, root.ID, true); err == nil {
		t.Fatal("canceled hub view succeeded")
	}

	// An oversized stored task state fails closed with the typed projection error.
	big := taskstate.State{Resolution: taskstate.Resolution{State: taskstate.ResolutionOpen}, Brief: strings.Repeat("b", MaxHostTaskStateBytes+1)}
	raw, err := big.Encode()
	if err != nil {
		t.Fatal(err)
	}
	peer, err := session.Open(e.StateInfo().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, err := peer.PutTaskState(ctx, root.ID, session.TaskStateWrite{Base: 0, Reason: "oversize", JSON: raw}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.WP8HubView(ctx, root.ID, false); err != ErrContextProjectionTooLarge {
		t.Fatalf("oversized state = %v, want ErrContextProjectionTooLarge", err)
	}
}

package runtime

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/protocol"
)

// A successful execution launch announces its child exactly once, in order, for its first committed Run. A second Start
// without a contract is refused and announces nothing new.
func TestExecutionChildAnnouncesOnlyItsFirstCommittedRun(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	initGitRepo(t, root)
	e, s := openTaskEngine(t, root)
	defer e.Close()
	defer s.Close()
	p := &executionRetryProvider{responses: []protocol.ProviderResponse{
		toolCallResponse("u", "work_unit_update", `{"id":"task","status":"completed","summary":"checked"}`),
		finalResponse("finished"),
	}}
	parent := newParentSession(t, e, p)
	events, unsubscribe := e.Events(256)
	defer unsubscribe()
	task, err := s.startExecutionTask(ctx, parent, "verify the isolated checkout", "", "", AgentOptions{MaxSteps: 4})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.RLock()
	run := s.runs[task.SessionID]
	s.mu.RUnlock()
	if run != nil {
		select {
		case <-run.done:
		case <-time.After(10 * time.Second):
			t.Fatal("the child's first run did not end")
		}
	}
	child := task.SessionID
	collect := func() []string {
		var got []string
		for {
			select {
			case ev := <-events:
				if ev.SessionID != child {
					continue
				}
				switch ev.Type {
				case "session.start", "worktree.created", "run.started":
					got = append(got, ev.Type)
				}
			default:
				return got
			}
		}
	}
	want := []string{"session.start", "worktree.created", "run.started"}
	if got := collect(); !reflect.DeepEqual(got, want) {
		t.Fatalf("child events = %v, want exactly %v", got, want)
	}
	if _, err := s.Start(ctx, child, AgentOptions{}); !errors.Is(err, ErrChildLaunchContract) {
		t.Fatalf("second start of the child: %v, want ErrChildLaunchContract", err)
	}
	if got := collect(); len(got) != 0 {
		t.Fatalf("a refused second start announced %v", got)
	}
}

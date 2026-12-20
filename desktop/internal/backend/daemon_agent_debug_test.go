package backend

import (
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func TestDebugContinueFlag(t *testing.T) {
	tests := []struct {
		name, epoch, input string
		want               bool
	}{
		{"fresh", "0", "", false},
		{"history", "1", "", true},
		{"followup", "1", "next", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := debugContinueFlag(tc.epoch, tc.input); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// The Embedded session has no debug.agent.watch: the page is told so and stops, without an error.
func TestWatchAgentDebugEmbeddedUnavailable(t *testing.T) {
	t.Setenv(DesktopHostEnv, "")
	batch, err := New().WatchAgentDebug(t.Context(), "s1", "r1", "")
	if err != nil || !batch.Unavailable || len(batch.Items) != 0 {
		t.Fatalf("embedded watch: %+v %v", batch, err)
	}
}

// DESK-W3 C07/C29/C75 against the pinned daemon: a debug start the Host refuses is the answer (no
// ordinary run, no Embedded Engine), and snapshot/watch refusals reach the page unchanged.
func TestDaemonAgentDebugRefusalsPassThrough(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	session, err := f.r.CreateSession(ctx, "agent debug fixture")
	if err != nil {
		t.Fatal(err)
	}
	h, attachment, err := f.r.daemonHostLocked()
	if err != nil {
		t.Fatal(err)
	}
	scope := h.client.Session(session.ID)

	// A session with no debug run: Desktop answers exactly what the Host answers, refusal or view.
	view, want := h.client.DebugAgentSnapshot(ctx, hostapi.DebugAgentSnapshotRequest{Scope: scope, AttachmentID: attachment.AttachmentID})
	snapshot, got := f.r.AgentDebugSnapshot(ctx, session.ID)
	if (want == nil) != (got == nil) || hostapi.CodeOf(got) != hostapi.CodeOf(want) {
		t.Fatalf("snapshot: got %v; Host %v", got, want)
	}
	if want == nil && (snapshot.RunID != view.RunID || snapshot.State != view.State || !snapshot.BreakpointsUnknown) {
		t.Fatalf("snapshot view: got %+v; Host %+v", snapshot, view)
	}
	if _, err := f.r.WatchAgentDebug(ctx, session.ID, "run-that-does-not-exist", ""); err == nil {
		t.Fatal("watch of an unknown run was not refused")
	}

	// No model is configured in the private root: the Host refuses the debug start.
	_, err = f.r.StartAgent(ctx, session.ID, AgentConfig{Policy: "read-only", Debug: &lcx.AgentDebugOptions{PauseOnStart: true}})
	if err == nil {
		t.Fatal("debug start without a model was admitted")
	}
	run, rerr := h.client.GetExecution(ctx, session.ID)
	if rerr != nil || run.RunID != "" {
		t.Fatalf("a refused debug start left a run: %+v %v (start: %v)", run, rerr, err)
	}
	if f.r.engine != nil || f.r.supervisor != nil {
		t.Fatal("daemon debug refusal created an Embedded Engine or supervisor")
	}
}

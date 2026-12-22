package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

type checkAcceptanceRecorder struct {
	hostapi.Transport
	accepted []hostapi.AcceptCheckResultRequest
}

func (s *checkAcceptanceRecorder) Call(ctx context.Context, method string, request json.RawMessage) (json.RawMessage, error) {
	if method == hostapi.MethodAcceptCheckResult {
		var got hostapi.AcceptCheckResultRequest
		if err := json.Unmarshal(request, &got); err != nil {
			return nil, err
		}
		s.accepted = append(s.accepted, got)
	}
	return s.Transport.Call(ctx, method, request)
}

func (s *checkAcceptanceRecorder) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	return s.Transport.Stream(ctx, method, request)
}

func recordCheckAcceptance(t *testing.T, r *Runtime) *checkAcceptanceRecorder {
	t.Helper()
	tr := daemonWorkspaceTransport(t, r)
	spy := &checkAcceptanceRecorder{Transport: tr}
	client, err := hostclient.Dial(context.Background(), spy, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	previous := r.host.client
	r.host.client = client
	r.mu.Unlock()
	t.Cleanup(func() {
		r.mu.Lock()
		r.host.client = previous
		r.mu.Unlock()
	})
	return spy
}

// daemonWorkspaceTransport returns the Runtime's workspace-scoped daemon transport for test spies.
func daemonWorkspaceTransport(t *testing.T, r *Runtime) workspaceTransport {
	t.Helper()
	r.mu.RLock()
	h, att := r.host, r.attachment
	r.mu.RUnlock()
	if h == nil || r.daemon == nil {
		t.Fatal("runtime has no open daemon workspace")
	}
	r.daemon.mu.Lock()
	inner, execT := r.daemon.transport, r.daemon.execTransport
	r.daemon.mu.Unlock()
	return workspaceTransport{inner: inner, exec: execT, view: hostapi.WorkspaceView{WorkspaceID: att.WorkspaceID}}
}

func TestHostTaskContextPagesAllReferences(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "inspect all references")
	if err != nil {
		t.Fatal(err)
	}
	reset, err := r.ResetContext(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[string]bool, 51)
	for i := range 51 {
		path := fmt.Sprintf("file-%02d.md", i)
		want[path] = true
		if _, err := r.EditTaskReference(ctx, session.ID, TaskReferenceEdit{Kind: "path", Target: path, State: "included"}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.host.client.WP8TaskContextView(ctx, hostapi.WP8TaskContextViewRequest{Scope: r.host.client.Session(session.ID)})
	if err != nil || !first.ReferenceHasMore || first.ReferenceNext == "" {
		t.Fatalf("fixture did not cross the Host's reference page: %+v, %v", first, err)
	}
	view, err := r.TaskState(ctx, session.ID)
	if err != nil || view.State.WindowStartSeq == nil || reset.State.WindowStartSeq == nil || *view.State.WindowStartSeq != *reset.State.WindowStartSeq || len(view.State.References) != len(want) {
		t.Fatalf("task context = %+v, %v; expected all references and the reset window", view, err)
	}
	for _, ref := range view.State.References {
		if !want[ref.Target] || ref.State != "included" {
			t.Fatalf("duplicate or unexpected reference: %+v", ref)
		}
		delete(want, ref.Target)
	}
}

func TestHostHubViewAvailableEventCursor(t *testing.T) {
	r, _ := openHostRuntime(t)
	ctx := context.Background()
	root, err := r.CreateSession(ctx, "inspect the Hub")
	if err != nil {
		t.Fatal(err)
	}
	v, err := r.HubView(ctx, root.ID)
	if err != nil || len(v.Agents) != 1 || v.Agents[0].SessionID != root.ID || v.EventCursor.State != "available" || v.EventCursor.Cursor == "" {
		t.Fatalf("authorized Hub view = %+v, %v", v, err)
	}
}

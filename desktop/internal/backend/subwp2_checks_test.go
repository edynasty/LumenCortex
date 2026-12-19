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

func recordCheckAcceptance(t *testing.T, r *Runtime) *checkAcceptanceRecorder {
	t.Helper()
	spy := &checkAcceptanceRecorder{Transport: r.host.embedded}
	client, err := hostclient.Dial(context.Background(), spy, hostClientName, HostClientVersion)
	if err != nil {
		t.Fatal(err)
	}
	r.host.client = client
	return spy
}

func TestHostChecksDetailAndAcceptRespectRevokedGrants(t *testing.T) {
	r := openChecksWorkspace(t, setupGitWorkspace(t), nil)
	ctx := context.Background()
	session, err := r.CreateSession(ctx, "review a check")
	if err != nil {
		t.Fatal(err)
	}
	shown := statusCheck(t, r, session.ID)
	if shown.Acceptance == nil || shown.Spec.CommandSummary != "configured command" {
		t.Fatalf("expected the redacted Host check and its acceptance target: %+v", shown)
	}
	target := CheckAcceptanceTarget{SpecDigest: shown.Acceptance.SpecDigest, ApprovalEpoch: shown.Acceptance.ApprovalEpoch, Fingerprint: shown.Acceptance.Fingerprint}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
	if v, err := r.SessionChecks(ctx, session.ID); hostCode(err) != hostapi.CodePermissionDenied || len(v.Checks) != 0 {
		t.Fatalf("checks detail returned %+v, %v after revocation", v, err)
	}
	if v, err := r.AcceptCheck(ctx, session.ID, shown.Spec.ID, target); hostCode(err) != hostapi.CodePermissionDenied || v.Seq != 0 {
		t.Fatalf("accept returned %+v, %v after revocation", v, err)
	}
	if rows, err := r.CheckResults(ctx, session.ID, -1, 0); err != nil || len(rows) != 0 {
		t.Fatalf("refused acceptance wrote results: %+v, %v", rows, err)
	}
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
	if err != nil || view.State.WindowStartSeq == nil || *view.State.WindowStartSeq != reset.State.WindowStartSeq || len(view.State.References) != len(want) {
		t.Fatalf("task context = %+v, %v; expected all references and the reset window", view, err)
	}
	for _, ref := range view.State.References {
		if !want[ref.Target] || ref.State != "included" {
			t.Fatalf("duplicate or unexpected reference: %+v", ref)
		}
		delete(want, ref.Target)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
	if v, err := r.TaskState(ctx, session.ID); hostCode(err) != hostapi.CodePermissionDenied || v.SessionID != "" || len(v.State.References) != 0 {
		t.Fatalf("task context returned %+v, %v after revocation", v, err)
	}
}

func TestHostHubViewWithheldEventCursorAndRevokedView(t *testing.T) {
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
	r.host.embedded.SetGrants(append([]string{hostapi.CapWP8HubView}, hostapi.WP8BaseCapabilities(hostapi.MethodWP8HubView, r.host.client.Session(root.ID), "")...))
	v, err = r.HubView(ctx, root.ID)
	if err != nil || v.EventCursor.State != "withheld" || v.EventCursor.Cursor != "" {
		t.Fatalf("event cursor was not withheld: %+v, %v", v, err)
	}
	r.host.embedded.SetGrants([]string{hostapi.CapSessionsRead})
	t.Cleanup(func() { r.host.embedded.SetGrants(nil) })
	if v, err := r.HubView(ctx, root.ID); hostCode(err) != hostapi.CodePermissionDenied || len(v.Agents) != 0 {
		t.Fatalf("Hub view returned %+v, %v after revocation", v, err)
	}
}

package backend

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

func openWP6Session(t *testing.T) (*Runtime, string) {
	t.Helper()
	config := useConfigDir(t)
	r, root := openHostRuntime(t)
	trustWorkspace(t, config, root)
	s, err := r.CreateSession(context.Background(), "observe the session")
	if err != nil {
		t.Fatal(err)
	}
	return r, s.ID
}

func TestSubWP2WP6ReadsFreshSession(t *testing.T) {
	t.Setenv("LCX_COGNITION", "0")
	ctx := context.Background()
	r, id := openWP6Session(t)

	window, err := r.GetSessionContextWindow(ctx, id)
	if err != nil || window.Scope.SessionID != id || window.ObservationID == "" || window.SampleStatus != "no_answer" || window.Occupancy != nil {
		t.Fatalf("Host context window of a fresh session: %+v, %v", window, err)
	}
	var segments []string
	for _, segment := range window.Segments {
		segments = append(segments, segment.Kind)
		if segment.Quality != "unknown" || segment.Tokens != nil {
			t.Fatalf("an unanswered request has no measured segment: %+v", segment)
		}
	}
	if !slices.Equal(segments, []string{"system", "state", "tools", "history"}) {
		t.Fatalf("Host context window segment kinds: %v", segments)
	}
	graph, err := r.GetContextGraph(ctx, id)
	if err != nil || graph.SessionID != id || len(graph.Nodes) == 0 || graph.AlertCoverage != "complete_for_snapshot" {
		t.Fatalf("Host context graph: %+v, %v", graph, err)
	}
	for _, node := range graph.Nodes {
		if !strings.HasPrefix(node.ID, "ref_") || !strings.HasPrefix(node.SourceRef, "ref_") {
			t.Fatalf("graph leaked an unscoped ref: %+v", node)
		}
	}
	verification, err := r.GetVerification(ctx, id)
	if err != nil || verification.Scope.SessionID != id || verification.RecordStatus != "unknown" || verification.VerifiedNow != nil {
		t.Fatalf("Host verification of a fresh session: %+v, %v", verification, err)
	}
}

func TestSubWP2ContextGraphPreservesScopedReferences(t *testing.T) {
	v := contextGraphFromHost(hostapi.ContextGraphView{
		Scope: hostapi.Scope{SessionID: "s1"}, StateVersion: "12", PrunedThrough: "42", AlertCoverage: "partial",
		Nodes:     []hostapi.ProjectedContextNode{{ID: "ref_node", Kind: "reference", Source: hostapi.ProjectedContextSource{Ref: "ref_source"}}},
		Links:     []hostapi.ContextLink{{From: "ref_root", To: "ref_node", Kind: "includes"}},
		Attention: []hostapi.ProjectedContextAttention{{NodeID: "ref_node", Reason: "selected_reference"}},
	})
	if v.StateVersion != 12 || v.PrunedThrough != 42 || v.AlertCoverage != "partial" {
		t.Fatalf("lost Host coverage or snapshot metadata: %+v", v)
	}
	if len(v.Nodes) != 1 || len(v.Links) != 1 || len(v.Attention) != 1 || v.Nodes[0].SourceRef != "ref_source" ||
		v.Links[0].To != v.Nodes[0].ID || v.Attention[0].NodeID != v.Nodes[0].ID || v.Attention[0].Summary != "" {
		t.Fatalf("lost scoped source, link or alert, or invented an alert summary: %+v", v)
	}
}

// Observe the actual round-trips to the real daemon Host, without a production test hook.
type wp6GraphTransport struct {
	hostapi.Transport
	attempts []bool
	codes    []hostapi.Code
}

func (s *wp6GraphTransport) Call(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
	if method != hostapi.MethodSessionContextGraph {
		return s.Transport.Call(ctx, method, raw)
	}
	var req hostapi.ContextGraphRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	s.attempts = append(s.attempts, req.IncludeExperience)
	out, err := s.Transport.Call(ctx, method, raw)
	s.codes = append(s.codes, hostCode(err))
	return out, err
}

func (s *wp6GraphTransport) Stream(ctx context.Context, method string, request json.RawMessage) (hostapi.Stream, error) {
	return s.Transport.Stream(ctx, method, request)
}

func TestSubWP2ContextGraphExperiencePosture(t *testing.T) {
	for _, tc := range []struct {
		name, reading string
		attempts      []bool
		codes         []hostapi.Code
	}{
		{"default_off", "0", []bool{false}, []hostapi.Code{""}},
		// LCX_COGNITION=1 grants the experience, so Desktop asks for it; the daemon's own cognition
		// posture is off (Core runtime/context_graph.go cognitionReadAllowed), so Core refuses the
		// experience and Desktop retries only the narrower graph.
		{"on", "1", []bool{true, false}, []hostapi.Code{hostapi.CodeNotSupported, ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LCX_COGNITION", tc.reading)
			ctx := context.Background()
			r, id := openWP6Session(t)
			tr := daemonWorkspaceTransport(t, r)
			trace := &wp6GraphTransport{Transport: tr}
			client, err := hostclient.Dial(ctx, trace, hostClientName, HostClientVersion)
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
			got, err := r.GetContextGraph(ctx, id)
			if err != nil || got.SessionID != id {
				t.Fatalf("context graph: %+v, %v", got, err)
			}
			if !slices.Equal(trace.attempts, tc.attempts) || !slices.Equal(trace.codes, tc.codes) {
				t.Fatalf("Host graph attempt options/codes: got %v/%v, want %v/%v", trace.attempts, trace.codes, tc.attempts, tc.codes)
			}
		})
	}
}

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/taskstate"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestContextGraphUsesCommittedEvidenceNotForgedEvents(t *testing.T) {
	e := openTestEngine(t)
	ctx := context.Background()
	id := newParentSession(t, e, &debuggerProvider{})
	if err := e.RegisterLifecycleHook(&platformHook{id: "deny-first", events: []LifecycleEvent{LifecycleBeforeToolCall}, fn: func(_ context.Context, r LifecycleRequest) (LifecycleResult, error) {
		if r.ToolArgs["path"] == "first.txt" {
			return LifecycleResult{Decision: HookDeny}, nil
		}
		return LifecycleResult{Decision: HookContinue}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	result, err := e.RunAgent(ctx, id, AgentOptions{Policy: "workspace", Interactive: true, MaxSteps: 4})
	if err != nil || result.Status != "completed" {
		t.Fatalf("run %+v %v", result, err)
	}
	e.events.publish("verification.completed", id, map[string]any{"status": "passed", "reasoning": "PRIVATE-SENTINEL"})
	e.events.publish("tool.end", id, map[string]any{"runId": "foreign", "executionId": "missing", "name": "write_file", "ok": true})
	graph, err := e.GetContextGraph(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	failed, completed := false, false
	for _, node := range graph.Nodes {
		if node.Kind == "tool" {
			failed = failed || node.Status == "failed"
			completed = completed || node.Status == "completed"
		}
		if node.Kind == "verification" && node.Status == "passed" {
			t.Fatal("forged verification entered context")
		}
	}
	if !failed || !completed {
		t.Fatalf("actual denied and completed calls not represented: %+v", graph)
	}
	if graph.RejectedCandidates < 2 {
		t.Fatalf("fabricated event accepted %+v", graph)
	}
	if len(graph.Attention) == 0 || graph.Attention[0].Reason != "recent_tool_failure" {
		t.Fatalf("failed call not prioritized: %+v", graph.Attention)
	}
	raw, _ := json.Marshal(graph)
	if strings.Contains(string(raw), "PRIVATE-SENTINEL") || strings.Contains(string(raw), "ONE") || strings.Contains(string(raw), "TWO") {
		t.Fatalf("raw body entered graph: %s", raw)
	}
	thread, err := e.ReadThread(ctx, id)
	if err != nil || thread.Evidence == nil || thread.Evidence.Items[0].Reason != "recent_tool_failure" {
		t.Fatalf("thread evidence %+v %v", thread, err)
	}
	before, err := e.TaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.GetContextGraph(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	after, err := e.TaskState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if before.Version != after.Version {
		t.Fatal("observation mutated authoritative state")
	}
	if _, err = e.RevokeSource(ctx, SourceSession, id, "context_test"); err != nil {
		t.Fatal(err)
	}
	if _, err = e.GetContextGraph(ctx, id); !errors.Is(err, session.ErrFenced) {
		t.Fatalf("revoked context read %v", err)
	}
}

func TestContextGraphExclusionsBoundsAndStaleVerification(t *testing.T) {
	e, _ := gitEngine(t)
	ctx := context.Background()
	h, err := e.NewSession(ctx, SessionOptions{Goal: "context bounds"})
	if err != nil {
		t.Fatal(err)
	}
	state, err := e.loadTaskState(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	state.References = []taskstate.Reference{{ID: "excluded", Kind: taskstate.RefPath, Target: "SECRET-EXCLUDED", State: taskstate.RefExcluded, By: taskstate.ByUser}, {ID: "suggested", Kind: taskstate.RefPath, Target: "NOT-ACCEPTED", State: taskstate.RefSuggested, By: taskstate.ByAgent}}
	state.Verification = &taskstate.VerificationRecord{Status: "passed", Fingerprint: "old-fingerprint", UpdatedAt: time.Now()}
	if _, err = e.putTaskState(ctx, h.ID, taskstate.ReasonUser, state, 0, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxContextEvents+1; i++ {
		e.events.publish("tool.end", h.ID, map[string]any{"name": "unknown", "ok": false})
	}
	graph, err := e.GetContextGraph(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !graph.Truncated {
		t.Fatal("candidate truncation hidden")
	}
	if len(graph.Attention) != 1 || graph.Attention[0].Reason != "unresolved_verification" {
		t.Fatalf("stale success trusted %+v", graph)
	}
	raw, _ := json.Marshal(graph)
	if strings.Contains(string(raw), "SECRET-EXCLUDED") || strings.Contains(string(raw), "NOT-ACCEPTED") {
		t.Fatal("excluded/suggested reference exposed")
	}
	nodes := make([]ContextNode, MaxContextNodes)
	for i := range nodes {
		nodes[i] = ContextNode{ID: strings.Repeat("n", 128), Kind: "tool", Status: "failed", Validation: "record_checked", Summary: strings.Repeat("x", 300)}
	}
	items := contextAttention(nodes)
	encoded, _ := json.Marshal(items)
	if len(items) > MaxAttentionItems || len(encoded) > MaxAttentionBytes {
		t.Fatalf("attention bound %d %d", len(items), len(encoded))
	}
}

func TestContextWindowProjectionLatestAnsweredAndReset(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "synthetic window observation"})
	if err != nil {
		t.Fatal(err)
	}
	read := func() ContextWindowObservation {
		t.Helper()
		out, err := e.ObserveContextWindow(ctx, h.ID)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if v := read(); v.SampleStatus != "no_answer" {
		t.Fatalf("fresh: %+v", v)
	}
	// A current-window claim needs a committed Task State floor, not the
	// default zero from an empty query. Establish the valid control explicitly.
	if _, err := e.putTaskState(ctx, h.ID, taskstate.ReasonUser, taskstate.State{}, 0, nil); err != nil {
		t.Fatal(err)
	}
	write := func(request string, step int, answer bool, budget string) {
		t.Helper()
		start := int64(0)
		if _, err := e.store.AdmitRequest(ctx, session.RequestAdmission{SessionID: h.ID, RunID: "synthetic-run", RequestID: request,
			Step: step, Purpose: session.PurposeMain, FirstSeq: &start, LastSeq: &start, LineageComplete: true}); err != nil {
			t.Fatal(err)
		}
		if !answer {
			return
		}
		if _, err := e.store.AppendAnswered(ctx, h.ID, request, protocol.Message{Role: "assistant", Content: "PRIVATE-ANSWER"}); err != nil {
			t.Fatal(err)
		}
		if budget != "" {
			raw := json.RawMessage(fmt.Sprintf(`{"projection":{"requestId":%q,"mode":"compact"},"window":{"dropped":2,"tokens":40},"contextBudget":%s}`, request, budget))
			if err := e.store.AppendStep(ctx, h.ID, int64(step), raw); err != nil {
				t.Fatal(err)
			}
		}
	}
	const valid = `{"version":1,"contextLimit":100,"limitSource":"default","outputReserve":10,"effectiveMargin":10,"usableLimit":80,"windowStartSeq":0,"system":10,"state":10,"tools":10,"history":10}`
	write("private-answered", 1, true, valid)
	write("private-admitted-but-unanswered", 2, false, "")
	first := read()
	if first.SampleStatus != "available" || first.ProjectionMode != "compact" || first.LimitSource != "default" ||
		first.SampleRelation != "current_window" || first.Step != "1" || first.Occupancy == nil || *first.Occupancy != 0.5 ||
		first.AnsweredAt == nil || first.Used.Quality != "estimated" || len(first.Segments) != 4 {
		t.Fatalf("wrong answered sample: %+v", first)
	}
	raw, err := json.Marshal(first)
	if err != nil || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "PRIVATE-ANSWER") {
		t.Fatalf("unsafe projection: %s, %v", raw, err)
	}
	state, err := e.loadTaskState(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	next, err := e.store.NextMessageSeq(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	state.WindowStartSeq = next
	if _, err := e.putTaskState(ctx, h.ID, taskstate.ReasonContextReset, state, 0, nil); err != nil {
		t.Fatal(err)
	}
	if after := read(); after.SampleRelation != "prior_window" || after.Occupancy != nil || after.LastReset == nil || after.Cut == first.Cut {
		t.Fatalf("reset simulated a current answer: %+v", after)
	}
	write("private-latest-unlinked", 3, true, "")
	if after := read(); after.Step != "3" || after.SampleStatus != "unknown" || after.Occupancy != nil {
		t.Fatalf("unsafe fallback: %+v", after)
	}
}

func TestContextGraphHostProjectionBoundsAndScope(t *testing.T) {
	const marker = "PRIVATE_UNRELATED_SESSION_OR_PATH"
	root := ContextNode{ID: marker, Kind: "session", Summary: marker, SourceRef: marker}
	graph := ContextGraphView{SessionID: marker, Nodes: []ContextNode{root}, Sources: []string{marker}}
	for i := 0; i < MaxAttentionItems+2; i++ {
		id := fmt.Sprintf("%s-%d", marker, i)
		graph.Nodes = append(graph.Nodes, ContextNode{ID: id, Kind: "experience", Summary: marker, SourceRef: marker, Status: "needs_revision", Validation: "contested", Freshness: "requires_condition_check"})
		graph.Links = append(graph.Links, ContextLink{From: root.ID, To: id, Kind: "experience"})
	}
	graph.Links = append(graph.Links, ContextLink{From: root.ID, To: "nonexistent", Kind: "experience"})
	projection := contextProjectionOptions{includeExperience: true}
	out, err := projectContextGraph(graph, projection, "scope-key-first")
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Nodes) != len(graph.Nodes) || len(out.Links) != len(graph.Links)-1 ||
		len(out.Attention) != MaxAttentionItems || out.AlertCoverage != "partial" || !out.Truncated ||
		out.Nodes[len(out.Nodes)-1].LabelCode != "experience_counterexample" || out.Attention[0].Reason != "experience_counterexample" {
		t.Fatalf("lost counterexample or wrong cap: %+v", out)
	}
	if raw, err := json.Marshal(out); err != nil || strings.Contains(string(raw), marker) {
		t.Fatalf("unsafe private projection: %s %v", raw, err)
	}
	other, err := projectContextGraph(graph, projection, "scope-key-second")
	if err != nil || out.Nodes[0].ID == other.Nodes[0].ID {
		t.Fatalf("unscoped handle: %+v %v", other, err)
	}
	off, err := projectContextGraph(graph, contextProjectionOptions{}, "scope-key-first")
	if err != nil || len(off.Nodes) != 1 || len(off.Attention) != 0 || len(off.Links) != 0 || off.ExperienceStatus != "not_requested" {
		t.Fatalf("experience-off: %+v %v", off, err)
	}
}

func TestContextGraphHostExperienceOptInHasNoImplicitActivation(t *testing.T) {
	ctx := context.Background()
	e := openTestEngine(t)
	h, err := e.NewSession(ctx, SessionOptions{Goal: "synthetic graph selection"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.CognitionState(ctx); !errors.Is(err, ErrCognitionDisabled) {
		t.Fatalf("initial posture %v", err)
	}
	plain, err := e.ObserveContextGraph(ctx, h.ID, false, "bound-test")
	if err != nil || plain.ExperienceStatus != "not_requested" {
		t.Fatalf("ordinary projection: %+v %v", plain, err)
	}
	if _, err := e.ObserveContextGraph(ctx, h.ID, true, "bound-test"); !errors.Is(err, ErrContextExperienceUnavailable) {
		t.Fatalf("experience unavailable: %v", err)
	}
	if _, err := e.CognitionState(ctx); !errors.Is(err, ErrCognitionDisabled) {
		t.Fatalf("read implicitly activated cognition: %v", err)
	}
}

func TestSessionVerificationObservationTriState(t *testing.T) {
	state := taskstate.State{}
	if v := projectVerificationObservation(state, "current"); v.VerifiedNow != nil {
		t.Fatalf("absent observation became truth: %+v", v)
	}
	state.Verification = &taskstate.VerificationRecord{Status: "passed", Fingerprint: "prior"}
	if v := projectVerificationObservation(state, ""); v.VerifiedNow != nil || v.Freshness != "unknown" {
		t.Fatalf("unknown observation: %+v", v)
	}
	if v := projectVerificationObservation(state, "current"); v.VerifiedNow == nil || *v.VerifiedNow || v.Freshness != "stale" {
		t.Fatalf("stale observation: %+v", v)
	}
	if v := projectVerificationObservation(state, "prior"); v.VerifiedNow == nil || !*v.VerifiedNow || !v.Claims.Complete {
		t.Fatalf("verified observation: %+v", v)
	}
}

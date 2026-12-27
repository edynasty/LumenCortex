package runtime

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/internal/knowledge"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/validity"
	"github.com/edynasty/LumenCortex/protocol"
)

func TestH01ProbePreservesPassedCheck(t *testing.T) {
	useGlobalConfig(t, modelConfig(`"title":{"enabled":false},"checks":{"ran":{"kind":"test","command":"true","required":true}}`))
	e, _ := gitEngine(t)
	approveChecks(t, e)
	id := newTestSession(t, e, "inspect").ID
	decideNow(t, e, id, "ran")
	before := indexOf(t, e, id)
	if n := indexNode(t, before, "check:ran"); n.Validity != validity.Valid || n.Basis != validity.BasisRuntime {
		t.Fatalf("missing original runtime proof: %+v", n)
	}
	// Observe each result before the completion gate can replace the proof.
	p := &exitProvider{fn: func(_ context.Context, n int, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
		if n == 1 {
			return toolCalls(tc("open", "probe", `{"action":"open","goal":"inspect"}`)), nil
		}
		step, status := "open", "opened"
		if n == 3 {
			step, status = "close", "closed"
		}
		if got := lastToolResult(req, step); !strings.Contains(got, status) {
			return protocol.ProviderResponse{}, fmt.Errorf("unexpected probe %s result: %s", step, got)
		}
		x := indexOf(t, e, id)
		if x.Cut.UnknownEffectAt != before.Cut.UnknownEffectAt || indexNode(t, x, "eval:1").Validity != validity.Valid ||
			indexNode(t, x, "check:ran").Validity != validity.Valid || isOwed(x, "check:ran") || invalidation(x, "check:ran") != nil {
			t.Errorf("probe %s invalidated the check: %+v", step, x)
		}
		if n == 2 {
			return toolCalls(tc("close", "probe", `{"action":"close","outcome":"refuted"}`)), nil
		}
		return finalResponse("inspected"), nil
	}}
	result, err := e.RunAgent(t.Context(), id, AgentOptions{ModelRef: bindRef(e, "c", p), Input: "inspect", ToolAllowlist: []string{"probe"}, MaxSteps: 3})
	if err != nil || result.Status != "completed" || p.n != 3 {
		t.Fatalf("probe run: status=%s requests=%d err=%v", result.Status, p.n, err)
	}
}

func TestH11ProbeExcludedBeforeExperienceStepCap(t *testing.T) {
	e, _, id := newProbeTrial(t)
	ctx := t.Context()
	if err := e.EnableCognition(ctx); err != nil {
		t.Fatal(err)
	}
	// Put the only replayable call beyond even the trace's overflow sentinel.
	var steps []protocol.ProviderResponse
	for i := 0; len(steps) <= knowledge.MaxExperienceSteps; i++ {
		steps = append(steps,
			toolCalls(tc(fmt.Sprintf("open%d", i), "probe", fmt.Sprintf(`{"action":"open","goal":"inspect %d"}`, i))),
			toolCalls(tc(fmt.Sprintf("close%d", i), "probe", fmt.Sprintf(`{"action":"close","outcome":"refuted","finding":"not %d"}`, i))))
	}
	steps = append(steps, toolCalls(tc("read", "read_file", `{"path":"b2.go"}`)))
	runProbeTurn(t, e, id, "inspect", steps...)
	rows, err := e.store.ListAnsweredExecutions(ctx, id, 0)
	if err != nil || len(rows) != len(steps) {
		t.Fatalf("expected %d admissions, got %d: %v", len(steps), len(rows), err)
	}
	for _, row := range rows[:len(rows)-1] {
		if row.ToolName != "probe" || row.Outcome != session.OutcomeComplete {
			t.Fatalf("unsettled probe: %+v", row)
		}
	}
	origin, err := e.store.ExperienceOrigin(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	trace := origin.Trace
	if mode, reason := trace.ExecutionEligibility(); mode != knowledge.ExperienceEligibilityExactReplay || reason != "" || len(trace.Steps) != 1 ||
		trace.Steps[0].Tool != "read_file" || trace.Steps[0].ExecutionID != rows[len(rows)-1].ExecutionID || trace.Steps[0].Outcome != "completed" {
		t.Fatalf("read-only trace lost exact replay: %s %s %+v", mode, reason, trace)
	}
}

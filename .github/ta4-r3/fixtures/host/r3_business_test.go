package host_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
	"github.com/edynasty/LumenCortex/protocol"
	"github.com/edynasty/LumenCortex/runtime"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestR3GateReceiptAndExplicitStart(t *testing.T) {
	h := newHarness(t, answer("r3 finished"), harnessOptions{trusted: true})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if hs := h.client.Handshake(); hs.HostAPI != hostapi.APIVersion || hs.Transport != hostapi.TransportEmbedded {
		t.Fatal("unexpected negotiated Host version")
	}
	id := h.session("r3 pending work").SessionID
	idle := func() {
		t.Helper()
		for h.supervisor.Active(id) {
			select {
			case <-ctx.Done():
				t.Fatal("supervisor stayed active")
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	if _, err := h.supervisor.Start(ctx, id, runtime.AgentOptions{Workflow: json.RawMessage(gateWorkflow), MaxSteps: 2}); err != nil {
		t.Fatal("gate seed rejected")
	}
	idle()
	// Get a host-owned process receipt for the already waiting, still unapproved workflow.
	first := must[hostapi.CommandReceipt](t)(h.start(id, "r3-before"))
	idle()
	v, err := h.client.WorkflowSummary(ctx, id)
	if err != nil || first.RunID == "" || first.SessionEpoch == "" || first.SessionID != id || v.SessionStatus != hostapi.SessionWaitingGate || !v.Present || v.CurrentAction != "done" || v.WorkflowStatus != "waiting_gate" || len(v.WaitingGates) != 1 || !v.WaitingGates[0].WaitingForApproval || v.RunID != first.RunID || v.RunEpoch != first.SessionEpoch || h.provider.calls.Load() != 0 {
		t.Fatal("expected correlated idle waiting run with no provider call")
	}
	approved, err := h.client.ApproveWorkflowGate(ctx, hostapi.ApproveWorkflowGateRequest{Scope: h.client.Session(id), WorkflowID: v.WorkflowID, ActionID: v.CurrentAction, GateID: v.WaitingGates[0].ID, ExpectedRevision: v.Revision, ExpectedRunID: v.RunID, ExpectedRunEpoch: v.RunEpoch})
	if err != nil || approved.Revision == v.Revision || approved.SessionStatus != v.SessionStatus || len(approved.PendingGates) != 0 || h.provider.calls.Load() != 0 || h.supervisor.Active(id) {
		t.Fatal("approval alone should not run the model")
	}
	second := h.settle(must[hostapi.CommandReceipt](t)(h.start(id, "r3-after")))
	if second.RunID == "" || second.SessionEpoch == "" || second.SessionEpoch == first.SessionEpoch || second.RunID == first.RunID || second.SessionID != id || second.Outcome != hostapi.OutcomeSucceeded || h.provider.calls.Load() != 1 {
		t.Fatal("explicit start did not advance the same workflow once")
	}
	before := must[hostapi.CommandReceipt](t)(h.client.CommandReceipt(ctx, hostapi.ReceiptRequest{Scope: h.client.Workspace(), CommandNamespace: first.CommandNamespace, CommandID: first.CommandID}))
	if before.Phase != hostapi.PhaseSettled || before.RunID != first.RunID || before.SessionEpoch != first.SessionEpoch || before.SettlementKind != hostapi.SettlementWaitingForApproval || before.Outcome != "" {
		t.Fatal("original pending settlement lost after successor")
	}
	raw, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	old, err := host.ProjectResponse(0, hostapi.MethodCommandReceipt, raw)
	if err != nil {
		t.Fatal(err)
	}
	var legacy hostapi.CommandReceipt
	if json.Unmarshal(old, &legacy) != nil || legacy.RunID != first.RunID || legacy.Phase != hostapi.PhaseSettled || legacy.SessionEpoch != "" || legacy.Outcome != "" || legacy.SettlementKind != "" {
		t.Fatal("legacy receipt invented an outcome or active execution")
	}
}
func r3PricedHarness(t *testing.T, p *scripted) *harness {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, "ws")
	xdg := filepath.Join(home, "xdg")
	for key, value := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": xdg, "XDG_STATE_HOME": filepath.Join(home, "state")} {
		t.Setenv(key, value)
	}
	for _, dir := range []string{root, filepath.Join(xdg, "lumencortex")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("r3 ordinary fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	doc := `{"model":"test/m0","providers":{"test":{"settings":{"baseURL":"http://127.0.0.1:9/v1"},"models":{"m0":{"modelID":"m0","limit":{"context":128000,"output":1024},"cost":{"input":1,"output":1},"profile":{"maxSteps":4,"maxToolCallsPerStep":2,"budget":{"maxToolCalls":6,"maxModelRequests":4,"tokenBudget":800000,"costLimitUsd":1}}}}}}}`
	if err := os.WriteFile(filepath.Join(xdg, "lumencortex", config.FileName), []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	engine, err := runtime.Open(runtime.Options{Workspace: root, ProviderFactory: func(config.ResolvedModel) (protocol.Provider, error) { return p, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.Close() })
	sup, err := runtime.NewRunSupervisor(engine)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sup.Close() })
	svc, err := host.NewEmbedded(host.Config{Engine: engine, Supervisor: sup, Principal: host.Principal{Name: "r3-test"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Close() })
	client, err := hostclient.Dial(context.Background(), svc, "r3-observer", "1")
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, workspace: root, engine: engine, supervisor: sup, server: svc, client: client, provider: p}
}
func TestR3IntentMeasuredLimits(t *testing.T) {
	ctx := context.Background()
	one, output := 1, 73
	tokenLimit, costLimit := int64(90000), int64(90000)
	higher, tokenHigh := 1500, int64(2000000)
	for _, tc := range []struct {
		name         string
		limits       *hostapi.ExecutionLimits
		calls, tools int
		ok           bool
	}{
		{"inherit", nil, 2, 2, true},
		{"larger", &hostapi.ExecutionLimits{MaxSteps: &higher, MaxTokens: &higher, MaxToolCallsPerStep: &higher, MaxToolCalls: &higher, MaxModelRequests: &higher, TokenBudget: &tokenHigh, CostLimit: &tokenHigh}, 2, 2, true},
		{"step", &hostapi.ExecutionLimits{MaxSteps: &one}, 1, 2, false},
		{"output", &hostapi.ExecutionLimits{MaxTokens: &output}, 2, 2, true},
		{"per-step", &hostapi.ExecutionLimits{MaxToolCallsPerStep: &one}, 2, 1, true},
		{"total", &hostapi.ExecutionLimits{MaxToolCalls: &one}, 1, 1, false},
		{"request", &hostapi.ExecutionLimits{MaxModelRequests: &one}, 1, 2, false},
		{"token", &hostapi.ExecutionLimits{TokenBudget: &tokenLimit}, 1, 2, false},
		{"cost", &hostapi.ExecutionLimits{CostLimit: &costLimit}, 1, 2, false},
	} {
		wire := make(chan protocol.ProviderRequest, 8)
		p := &scripted{fn: func(_ context.Context, n int64, req protocol.ProviderRequest) (protocol.ProviderResponse, error) {
			wire <- req
			usage := protocol.Usage{PromptTokens: 100000, CompletionTokens: 5, TotalTokens: 100005, InputUsage: &protocol.InputUsage{Ordinary: protocol.TokenBucket{Tokens: 100000, Known: 1}, Read: protocol.TokenBucket{Known: 1}, WriteNotApplicable: 1, CompleteInputs: 1, CompleteOutputs: 1, ReportedTotals: 1}}
			if n == 1 {
				var tools []protocol.ToolCall
				for i := range 3 {
					tools = append(tools, protocol.ToolCall{ID: fmt.Sprintf("read-%d", i), Name: "read_file", Arguments: json.RawMessage(`{"path":"README.md"}`)})
				}
				return protocol.ProviderResponse{Message: protocol.Message{ToolCalls: tools}, Usage: usage, FinishReason: "tool_calls"}, nil
			}
			return protocol.ProviderResponse{Message: protocol.Message{Content: "finished"}, Usage: usage, FinishReason: "stop"}, nil
		}}
		h := r3PricedHarness(t, p)
		id := h.session("read the r3 fixture").SessionID
		r, err := h.client.StartIntent(ctx, hostapi.StartIntentRequest{Scope: h.client.Session(id), CommandID: "r3-" + tc.name, Mode: hostapi.ModeNonInteractive, Policy: hostapi.PolicyReadOnly, Limits: tc.limits})
		if err != nil {
			t.Fatalf("%s rejected", tc.name)
		}
		r = h.settle(r)
		if r.EffectiveIntent == nil || r.EffectiveIntent.Mode != hostapi.ModeNonInteractive || p.calls.Load() != int64(tc.calls) || len(wire) != tc.calls || (r.Outcome == hostapi.OutcomeSucceeded) != tc.ok {
			t.Fatalf("%s: admission or requests", tc.name)
		}
		state, err := h.client.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		expectedKind := map[string]string{"step": "max_steps", "total": "budget:tool_calls", "request": "budget:model_requests", "token": "budget:tokens", "cost": "budget:cost"}[tc.name]
		if tc.ok {
			if state.Status != hostapi.SessionCompleted || state.ErrorKind != "" || state.Final == nil || *state.Final != "finished" {
				t.Fatalf("%s: expected answered session", tc.name)
			}
		} else if expectedKind == "" || state.ErrorKind != expectedKind || state.Status != hostapi.SessionInterrupted || r.Outcome != hostapi.OutcomeUnknown {
			t.Fatalf("%s: terminal disagrees with measured limit: %s / %s / %s", tc.name, state.Status, state.ErrorKind, r.Outcome)
		}
		limits := r.EffectiveIntent.Limits
		if tc.name == "inherit" || tc.name == "larger" {
			if limits.MaxSteps == nil || *limits.MaxSteps != 4 || limits.MaxToolCallsPerStep == nil || *limits.MaxToolCallsPerStep != 2 || limits.MaxToolCalls == nil || *limits.MaxToolCalls != 6 || limits.MaxModelRequests == nil || *limits.MaxModelRequests != 4 || limits.TokenBudget == nil || *limits.TokenBudget != 800000 || limits.CostLimit == nil || *limits.CostLimit != 1000000 {
				t.Fatalf("%s did not select configured ceilings", tc.name)
			}
		}
		for range tc.calls {
			req := <-wire
			want := 1024
			if tc.name == "output" {
				want = 73
			}
			if req.MaxTokens != want {
				t.Fatalf("%s output ceiling: %d", tc.name, req.MaxTokens)
			}
		}
		page, err := h.client.MessageViews(ctx, hostapi.MessageViewsRequest{Scope: h.client.Session(id)})
		if err != nil {
			t.Fatal(err)
		}
		pairs := map[string]int{}
		for _, msg := range page.Messages {
			if msg.Kind == hostapi.MessageKindToolResult {
				pairs[msg.ToolCallID]++
			}
		}
		if len(pairs) != tc.tools {
			t.Fatalf("%s: observed %d results", tc.name, len(pairs))
		}
		successes := map[string]int{}
		trace, err := h.engine.MessagePage(ctx, id, -1, 50)
		if err != nil || trace.HasMore {
			t.Fatal("ordinary fixture trace incomplete")
		}
		for _, row := range trace.Messages {
			if row.Role == "tool" {
				var msg protocol.Message
				if row.Withheld || json.Unmarshal(row.JSON, &msg) != nil || msg.Name != "read_file" || msg.Origin != "" || !strings.Contains(msg.Content, "r3 ordinary fixture") {
					t.Fatalf("%s: fixture read was not executed successfully", tc.name)
				}
				successes[msg.ToolCallID]++
			}
		}
		if len(successes) != tc.tools {
			t.Fatalf("%s: executed results differ from published count", tc.name)
		}
		for i := range tc.tools {
			k := fmt.Sprintf("read-%d", i)
			if pairs[k] != 1 || successes[k] != 1 {
				t.Fatalf("%s unmatched result", tc.name)
			}
		}
		t.Logf("r3 ordinary %s: requests=%d reads=%d terminal=%s cause=%s", tc.name, tc.calls, tc.tools, state.Status, state.ErrorKind)
	}
}
func TestR3IntentInvalidMeasurements(t *testing.T) {
	h := newHarness(t, answer("unexpected"), harnessOptions{})
	ctx := context.Background()
	id := h.session("numeric bounds").SessionID
	for i := range 7 {
		for j := range 3 {
			small := []int{0, -1, hostapi.MaxIntentCount + 1}[j]
			ceiling := int64(hostapi.MaxIntentTokenBudget)
			if i == 6 {
				ceiling = int64(hostapi.MaxIntentCostMicrosUSD)
			}
			large := []int64{0, -1, ceiling + 1}[j]
			var v hostapi.ExecutionLimits
			switch i {
			case 0:
				v.MaxSteps = &small
			case 1:
				v.MaxTokens = &small
			case 2:
				v.MaxToolCallsPerStep = &small
			case 3:
				v.MaxToolCalls = &small
			case 4:
				v.MaxModelRequests = &small
			case 5:
				v.TokenBudget = &large
			case 6:
				v.CostLimit = &large
			}
			_, err := h.client.StartIntent(ctx, hostapi.StartIntentRequest{Scope: h.client.Session(id), CommandID: fmt.Sprintf("r3-numeric-%d-%d", i, j), Mode: hostapi.ModeInteractive, Limits: &v})
			if hostapi.CodeOf(err) != hostapi.CodeInvalidArgument {
				t.Fatalf("field %d case %d: expected typed numeric error", i, j)
			}
		}
	}
	state, err := h.engine.RunIdentity(ctx, id)
	if err != nil || state.Epoch != 0 || h.provider.calls.Load() != 0 {
		t.Fatal("invalid numeric limits reached a model")
	}
}

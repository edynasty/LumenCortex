package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/window"
	"github.com/edynasty/LumenCortex/protocol"
)

// catalogFake is a toolset whose catalog holds tools the policy withholds: Specs applies the policy
// (it returns only visible names), Catalog returns every registered tool with its origin.
type catalogFake struct {
	visible []string
}

func (c catalogFake) Specs(allow []string) []protocol.ToolSpec {
	out := make([]protocol.ToolSpec, 0, len(c.visible))
	for _, name := range c.visible {
		if allow != nil && !slices.Contains(allow, name) {
			continue
		}
		out = append(out, protocol.ToolSpec{Name: name, Permission: "read"})
	}
	return out
}

func (catalogFake) Execute(context.Context, string, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	return protocol.ToolResult{}, nil
}

func (catalogFake) Catalog() []toolset.CatalogTool {
	return []toolset.CatalogTool{
		{Spec: protocol.ToolSpec{Name: "read_file", Permission: "read"}, Source: "builtin"},
		{Spec: protocol.ToolSpec{Name: "bash", Permission: "exec"}, Source: "builtin"},
		{Spec: protocol.ToolSpec{Name: "lsp_hover", Permission: "read"}, Source: "lsp"},
		{Spec: protocol.ToolSpec{Name: "mcp__helper__lookup", Permission: "read"}, Source: "mcp:helper"},
	}
}

type changingCatalog struct {
	catalogFake
	observations int
}

func (c *changingCatalog) Specs(allow []string) []protocol.ToolSpec {
	c.observations++
	if c.observations > 1 {
		return nil
	}
	return []protocol.ToolSpec{{Name: "mcp__helper__lookup", Permission: "exec", Description: "Look up. Keep this sentence. (MCP server: helper)"}}
}

func TestUsageStatusCompactSchemaAndGrant(t *testing.T) {
	set, err := toolset.New(toolset.Options{Workspace: t.TempDir(), Policy: toolset.PolicyReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	set.BindUsageStatus(func(context.Context) (protocol.UsageStatus, error) {
		reads++
		return protocol.UsageStatus{Self: protocol.UsageTotals{Requests: 42}, ProviderQuota: "unknown"}, nil
	})
	grant := StepToolsInput{Allowlist: []string{"usage_status"}}
	offer := IncludedStepTools(set, grant)
	if len(offer) != 1 || offer[0].Source != "builtin" {
		t.Fatalf("read-only grant: %+v", offer)
	}
	spec := presentStepTools(offer, config.ProfileCompact, ModeCompact)[0]
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("compact usage_status: %d JSON bytes, %d local estimator units", len(raw), window.EstimateBytes(raw))
	if spec.Name != "usage_status" || spec.Permission != "read" || spec.MutatesWorkspace ||
		!strings.Contains(spec.Description, "descendant") || !strings.Contains(spec.Description, "not a bill") ||
		toolset.ValidateToolArgs(spec, map[string]any{}) != nil || reads != 0 {
		t.Fatalf("compact status schema or eager observation: %+v reads=%d", spec, reads)
	}
	foreign := map[string]any{"session_id": "foreign"}
	if toolset.ValidateToolArgs(spec, foreign) == nil {
		t.Fatal("schema allowed a caller-supplied session")
	}
	if _, err := set.Execute(t.Context(), spec.Name, foreign, nil); err == nil || reads != 0 {
		t.Fatalf("direct dispatch allowed a foreign session: reads=%d err=%v", reads, err)
	}
	result, err := set.Execute(t.Context(), spec.Name, nil, nil)
	var status protocol.UsageStatus
	if err != nil || !result.OK || json.Unmarshal([]byte(result.Content), &status) != nil || status.Self.Requests != 42 || status.ProviderQuota != "unknown" || reads != 1 {
		t.Fatalf("observation=%+v reads=%d err=%v", result, reads, err)
	}
	grant.Denylist = []string{spec.Name}
	if got := IncludedStepTools(set, grant); len(got) != 0 {
		t.Fatalf("denied tool offered: %+v", got)
	}
}

func TestStepToolGrantUsesOnePolicyObservation(t *testing.T) {
	tools := &changingCatalog{}
	got := IncludedStepTools(tools, StepToolsInput{Allowlist: []string{"mcp__helper__lookup"}})
	if len(got) != 1 || got[0].Spec.Permission != "exec" || tools.observations != 1 {
		t.Fatalf("policy observations=%d: dispatch must use the granted spec, not stale catalog metadata: %+v", tools.observations, got)
	}
	for _, profile := range []string{"", config.ProfileCompact} {
		wire := presentStepTools(got, profile, ModeCompact)[0]
		if wire.Permission != "read" || wire.Description != got[0].Spec.Description {
			t.Fatalf("permission refresh rewrote the registered presentation: %+v", wire)
		}
	}
}

// The report lists every tool a step could offer, names the filter that withheld each one, and its
// included entries are exactly the step's specs.
func TestStepToolsReportsWithheldTools(t *testing.T) {
	tools := catalogFake{visible: []string{"read_file", "lsp_hover", "mcp__helper__lookup"}}
	in := StepToolsInput{Allowlist: []string{"read_file", "lsp_hover", "mcp__helper__lookup", "work_unit_list", "note_write"}, Denylist: []string{"lsp_hover"}}

	// StepSpecs keeps its composition order (toolset tools, then task tools) and is not the wire order:
	// Loop.Run sends IncludedStepTools, which StepTools sorts by name.
	specs := StepSpecs(tools, in)
	names := specNames(specs)
	if !slices.Equal(names, []string{"read_file", "mcp__helper__lookup", "work_unit_list", "note_write"}) {
		t.Fatalf("step specs=%v", names)
	}

	status := map[string]StepTool{}
	for _, entry := range StepTools(tools, in) {
		status[entry.Spec.Name] = entry
	}
	if got := status["read_file"]; !got.Included || got.Reason != "" || got.Source != "builtin" {
		t.Fatalf("read_file=%+v", got)
	}
	if got := status["bash"]; got.Included || got.Reason != ToolReasonPolicy {
		t.Fatalf("shell=%+v", got)
	}
	if got := status["lsp_hover"]; got.Included || got.Reason != ToolReasonDenylist {
		t.Fatalf("lsp_hover=%+v", got)
	}
	if got := status["mcp__helper__lookup"]; !got.Included || got.Source != "mcp:helper" {
		t.Fatalf("mcp tool=%+v", got)
	}
	if got := status["start_task"]; got.Included || got.Reason != ToolReasonDelegation || got.Source != "delegation" {
		t.Fatalf("start_task=%+v", got)
	}
	if got := status["note_write"]; !got.Included || got.Source != "task" {
		t.Fatalf("note_write=%+v", got)
	}
	if got := status["work_unit_update"]; got.Included || got.Reason != ToolReasonAllowlist {
		t.Fatalf("work_unit_update=%+v", got)
	}

	included := 0
	for _, entry := range status {
		if entry.Included {
			included++
		}
	}
	if included != len(specs) {
		t.Fatalf("included=%d specs=%d", included, len(specs))
	}
}

// A granted delegation offers start_task; a deny entry removes it again.
func TestStepToolsDelegationGrantAndDenylist(t *testing.T) {
	tools := catalogFake{visible: []string{"read_file"}}
	status := map[string]StepTool{}
	for _, entry := range StepTools(tools, StepToolsInput{Delegation: DelegationPropose}) {
		status[entry.Spec.Name] = entry
	}
	if got := status["start_task"]; !got.Included {
		t.Fatalf("start_task=%+v", got)
	}
	status = map[string]StepTool{}
	for _, entry := range StepTools(tools, StepToolsInput{Delegation: DelegationPropose, Denylist: []string{"start_task"}}) {
		status[entry.Spec.Name] = entry
	}
	if got := status["start_task"]; got.Included || got.Reason != ToolReasonDenylist {
		t.Fatalf("denied start_task=%+v", got)
	}
	// Isolated without a task starter offers nothing: child ownership requires a supervisor.
	status = map[string]StepTool{}
	for _, entry := range StepTools(tools, StepToolsInput{Delegation: DelegationIsolated}) {
		status[entry.Spec.Name] = entry
	}
	if got := status["start_task"]; got.Included || got.Reason != ToolReasonDelegation {
		t.Fatalf("isolated start_task=%+v", got)
	}
}

func TestProbeCatalogUsesPhysicalRouteMinimum(t *testing.T) {
	models := map[config.ModelRef]Model{
		"large":   {ToolCalling: true, Context: 128_000},
		"exact":   {ToolCalling: true, Context: 32_000},
		"below":   {ToolCalling: true, Context: 31_999},
		"small":   {ToolCalling: true, Context: 8_000},
		"default": {ToolCalling: true, Context: config.DefaultContext, DefaultContext: true},
		"unknown": {ToolCalling: true},
		"text":    {Context: 8_000},
	}
	for _, tc := range []struct {
		primary  config.ModelRef
		failover []config.ModelRef
		want     int
	}{
		{"small", nil, 8_000},
		{"below", []config.ModelRef{"large"}, 31_999},
		{"exact", []config.ModelRef{"large"}, 32_000},
		{"large", []config.ModelRef{"exact", "small"}, 8_000},
		{"large", []config.ModelRef{"large", "exact", "text"}, 32_000},
		{"large", []config.ModelRef{"text"}, 128_000},
		{"default", nil, 0},
		{"large", []config.ModelRef{"default"}, 0},
		{"large", []config.ModelRef{"unknown"}, 0},
		{"large", []config.ModelRef{"missing"}, 0},
	} {
		limit := ToolContext(models, tc.primary, tc.failover)
		if limit != tc.want {
			t.Fatalf("%s + %v: physical context %d, want %d", tc.primary, tc.failover, limit, tc.want)
		}
		in := StepToolsInput{Context: limit, Allowlist: []string{toolProbe}}
		want := tc.want >= 32_000
		tools := catalogFake{}
		if got := slices.ContainsFunc(StepTools(tools, in), func(st StepTool) bool { return st.Spec.Name == toolProbe }); got != want {
			t.Fatalf("context %d: report contains probe = %t", limit, got)
		}
		specs := StepSpecs(tools, in)
		wire := IncludedStepTools(tools, in)
		if !want {
			if len(specs) != 0 || len(wire) != 0 {
				t.Fatalf("context %d: explicit grant bypassed physical minimum: %+v / %+v", limit, specs, wire)
			}
			continue
		}
		if len(specs) != 1 || specs[0].Name != toolProbe || len(wire) != 1 || wire[0].Spec.Name != toolProbe || wire[0].Source != "task" {
			t.Fatalf("context %d: dispatch and provider disagree: %+v / %+v", limit, specs, wire)
		}
	}
}

func TestProbeSchemaAndAdmission(t *testing.T) {
	tools := catalogFake{}
	for _, in := range []StepToolsInput{
		{Context: 32_000, Denylist: []string{"probe"}},
		{Context: 32_000, Allowlist: []string{toolset.ToolUseExtension}},
	} {
		if _, ok := toolSpecOf(StepSpecs(tools, in), toolProbe); ok {
			t.Fatalf("probe escaped filters: %+v", in)
		}
	}
	spec, ok := toolSpecOf(StepSpecs(tools, StepToolsInput{Context: 32_000}), toolProbe)
	if !ok || spec.Permission != "read" || spec.MutatesWorkspace || callbackSpec(spec) {
		t.Fatalf("probe must be a top-level session-only operation: %+v", spec)
	}
	for _, args := range []map[string]any{
		{"action": "open", "goal": "locate the mismatch"},
		{"action": "close", "outcome": "refuted"},
		{"action": "close", "outcome": "abandoned"},
		{"action": "close", "outcome": "confirmed", "finding": "the cache key differs"},
	} {
		if err := toolset.ValidateToolArgs(spec, args); err != nil {
			t.Fatalf("valid probe %v: %v", args, err)
		}
	}
	for _, args := range []map[string]any{
		{"goal": "missing action"}, {"action": "fold"}, {"action": "close", "outcome": "other"},
		{"action": "close", "outcome": "confirmed", "anchor": "untrusted"},
	} {
		if err := toolset.ValidateToolArgs(spec, args); err == nil {
			t.Fatalf("accepted invalid probe %v", args)
		}
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("probe: %d JSON bytes, %d window.Estimate units; single-tool list: %d bytes, %d units", len(raw), window.Estimate(spec), len(raw)+2, window.Estimate([]protocol.ToolSpec{spec}))
}

func specNames(specs []protocol.ToolSpec) []string {
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		names = append(names, spec.Name)
	}
	return names
}

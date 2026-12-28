package runtime

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"
)

func TestReadOnlyAndChildPromptDescribeAvailableAuthority(t *testing.T) {
	if policy := policyAuthority("read-only"); !strings.Contains(policy, "read and search") || !strings.Contains(policy, "cannot change project files") {
		t.Fatalf("read-only authority: %s", policy)
	}
	for _, tc := range []struct{ prompt, absent string }{{explorePrompt, "lsp_*"}, {workerPrompt, "note_write"}} {
		if strings.Contains(tc.prompt, tc.absent) {
			t.Fatalf("child assumed optional tool %s", tc.absent)
		}
	}
}

func TestV2VerificationVerifierWanted(t *testing.T) {
	cases := []struct {
		name   string
		v      *VerificationOptions
		review bool
		want   bool
	}{
		{"no options", nil, false, false},
		{"review without options", nil, true, false},
		{"empty options", &VerificationOptions{}, false, false},
		{"semantic", &VerificationOptions{RequireSemantic: true}, false, true},
		{"independent", &VerificationOptions{RequireIndependent: true}, false, true},
		{"review option", &VerificationOptions{Review: true}, false, true},
		{"enabled review", &VerificationOptions{}, true, true},
	}
	for _, tc := range cases {
		if got := verificationVerifierWanted(tc.v, tc.review); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A host prompt and a verification opt-in reach the first request and the report alike, and the claim
// tool is offered in both.
func TestV2HostPromptAndVerificationClaimMatchTheRun(t *testing.T) {
	f := newPromptFixture(t, true)
	setProjectChecks(t, f.workspace, `{"answer":{"kind":"semantic","command":"test -f .lumencortex/skills/project-skill/SKILL.md","files":[]}}`)
	approveChecks(t, f.engine)
	provider := &recordingProvider{final: "answered"}
	bindRef(f.engine, "a", provider)
	supervisor, err := NewRunSupervisor(f.engine)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	handle := newTestSession(t, f.engine, "verify the export")
	opts := AgentOptions{Policy: "full", MaxSteps: 2, SystemPrompt: "HOST PREFIX",
		Verification: &VerificationOptions{RequireSemantic: true}}
	if _, err := supervisor.Start(context.Background(), handle.ID, opts); err != nil {
		t.Fatal(err)
	}
	waitUntilIdle(t, supervisor, handle.ID, 5*time.Second)
	if len(provider.requests) == 0 {
		t.Fatal("the verified run sent no request")
	}
	sent := provider.requests[0]
	if base := sent.Messages[0]; base.Role != "system" || base.Content != "HOST PREFIX" {
		t.Fatalf("first message = %+v, want the host prefix", base)
	}
	sentTools := map[string]string{}
	for _, spec := range sent.Tools {
		sentTools[spec.Name] = spec.Permission
	}
	if _, ok := sentTools["claim_write"]; !ok {
		t.Fatalf("the verified run was not offered claim_write: %v", sentTools)
	}

	report, err := f.engine.EffectivePrompt(context.Background(), EffectivePromptRequest{
		SessionID: handle.ID, Policy: "full", SystemPrompt: "HOST PREFIX",
		Verification: &VerificationOptions{RequireSemantic: true}, Subagents: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Layers[0].Text != "HOST PREFIX" {
		t.Fatalf("report base layer = %q, want the host prefix", report.Layers[0].Text)
	}
	reported := map[string]string{}
	for _, tool := range report.Tools {
		if tool.Included {
			reported[tool.Name] = tool.Permission
		}
	}
	if !maps.Equal(reported, sentTools) {
		t.Fatalf("report=%v\nrun=%v", reported, sentTools)
	}
}

// Without a verification or review opt-in, claim_write is withheld from the run, the report and the
// catalog alike; a denylisted claim_write is withheld even with the opt-in.
func TestV2ClaimWriteIsWithheldWithoutAnOptIn(t *testing.T) {
	f := newPromptFixture(t, true)
	provider := &recordingProvider{final: "answered"}
	bindRef(f.engine, "a", provider)
	supervisor, err := NewRunSupervisor(f.engine)
	if err != nil {
		t.Fatal(err)
	}
	defer supervisor.Close()
	handle := newTestSession(t, f.engine, "plain run")
	if _, err := supervisor.Start(context.Background(), handle.ID, AgentOptions{Policy: "full", MaxSteps: 2}); err != nil {
		t.Fatal(err)
	}
	waitUntilIdle(t, supervisor, handle.ID, 5*time.Second)
	if len(provider.requests) != 1 {
		t.Fatalf("requests=%d", len(provider.requests))
	}
	for _, spec := range provider.requests[0].Tools {
		if spec.Name == "claim_write" {
			t.Fatal("a run without a verification opt-in was offered claim_write")
		}
	}
	report, err := f.engine.EffectivePrompt(context.Background(), EffectivePromptRequest{
		SessionID: handle.ID, Policy: "full", Subagents: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range report.Tools {
		if tool.Name == "claim_write" && tool.Included {
			t.Fatal("the report lists claim_write without a verification opt-in")
		}
	}
	capabilities, err := f.engine.Capabilities(context.Background(), CapabilityQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, capability := range capabilities {
		if capability.ToolID == "claim_write" {
			t.Fatal("the catalog lists claim_write without a verification opt-in")
		}
	}

	denied, err := f.engine.EffectivePrompt(context.Background(), EffectivePromptRequest{
		SessionID: handle.ID, Policy: "full", Subagents: true, ToolDenylist: []string{"claim_write"},
		Verification: &VerificationOptions{RequireSemantic: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range denied.Tools {
		if tool.Name == "claim_write" && tool.Included {
			t.Fatal("a denylisted claim_write is listed as offered")
		}
	}
}

func TestV2CatalogListsClaimWriteOnlyWithAnOptIn(t *testing.T) {
	f := newPromptFixture(t, true)
	listed := func(query CapabilityQuery) bool {
		t.Helper()
		capabilities, err := f.engine.Capabilities(context.Background(), query)
		if err != nil {
			t.Fatal(err)
		}
		for _, capability := range capabilities {
			if strings.EqualFold(capability.ToolID, "claim_write") {
				return true
			}
		}
		return false
	}
	if listed(CapabilityQuery{}) {
		t.Fatal("the default catalog lists claim_write")
	}
	if !listed(CapabilityQuery{Verification: &VerificationOptions{RequireSemantic: true}}) {
		t.Fatal("a verified catalog does not list claim_write")
	}
	if !listed(CapabilityQuery{Review: &ReviewOptions{Enabled: true}}) {
		t.Fatal("a reviewed catalog does not list claim_write")
	}

	plain, err := f.engine.ToolSchemaCost(context.Background(), CapabilityQuery{})
	if err != nil {
		t.Fatal(err)
	}
	verified, err := f.engine.ToolSchemaCost(context.Background(), CapabilityQuery{Verification: &VerificationOptions{RequireSemantic: true}})
	if err != nil {
		t.Fatal(err)
	}
	if verified.BuiltinTools != plain.BuiltinTools+1 || verified.BuiltinBytes <= plain.BuiltinBytes {
		t.Fatalf("verified schema cost %d tools / %d bytes, plain %d tools / %d bytes: want one more tool and more bytes",
			verified.BuiltinTools, verified.BuiltinBytes, plain.BuiltinTools, plain.BuiltinBytes)
	}
}

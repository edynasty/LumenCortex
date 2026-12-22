package backend

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/edynasty/LumenCortex/hostapi"
)

func TestLegacyMCPMaskedSecretUsesPreserveWithoutRedactedLiteral(t *testing.T) {
	cfg := MCPConfig{ID: "stdio", Command: "server", Env: map[string]string{"TOKEN": mcpRedacted}}
	patch := legacyMCPConfigPatch(cfg)
	raw, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	wire := string(raw)
	if strings.Contains(wire, mcpRedacted) {
		t.Fatalf("masked value was sent back literally: %s", wire)
	}
	if !patch.Env["TOKEN"].PreserveExisting || patch.Env["TOKEN"].Value != "" || patch.Env["TOKEN"].Remove {
		t.Fatalf("masked value did not become Core preserve operation: %#v", patch.Env["TOKEN"])
	}
}

func TestMCPPatchRejectsRedactedLiteral(t *testing.T) {
	value := mcpRedacted
	if !mcpPatchHasRedaction(&hostapi.MCPConfigRecordPatch{ServerID: "stdio", Command: &value}) {
		t.Fatal("redacted command was not rejected")
	}
	if mcpPatchHasRedaction(&hostapi.MCPConfigRecordPatch{
		ServerID: "stdio", Env: map[string]hostapi.MCPConfigSecretPatch{"TOKEN": {PreserveExisting: true}},
	}) {
		t.Fatal("preserve operation was treated as redacted literal")
	}
}

func TestDaemonMCPConfigMaskedRoundTripAndLiveReads(t *testing.T) {
	f := newDaemonFixture(t)
	f.open(t)
	f.trust(t)
	ctx := t.Context()
	const serverID = "fixture-mcp"
	const envKey = "FIXTURE_MCP_SECRET"
	const envRef = "{secret:FIXTURE_MCP_SECRET}"

	initial, err := f.r.MCPConfigScopeView(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	if len(initial.Records) != 0 {
		t.Fatalf("global MCP records before test = %d", len(initial.Records))
	}
	created, err := f.r.ApplyMCPConfigChange(ctx, DaemonMCPChange{
		Scope: "global", AttachmentID: initial.AttachmentID, ExpectedDigest: initial.ScopeDigest, ServerID: serverID,
		Record: &hostapi.MCPConfigRecordPatch{
			ServerID: serverID, Command: stringPtr("/bin/false"),
			Env: map[string]hostapi.MCPConfigSecretPatch{envKey: {Value: envRef}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Persisted.Digest == initial.ScopeDigest {
		t.Fatal("upsert did not advance the persisted digest")
	}

	masked, err := f.r.MCPConfigScopeView(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	if len(masked.Records) != 1 || !masked.Records[0].Env[envKey].Masked {
		t.Fatalf("masked MCP record missing secret marker: records=%d", len(masked.Records))
	}
	maskedJSON, err := json.Marshal(masked)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(maskedJSON), envRef) || strings.Contains(string(maskedJSON), mcpRedacted) {
		t.Fatal("scope view disclosed secret reference or redaction literal")
	}

	// The legacy binding uses the digest cached by the successful scope read. Its masked value is
	// converted to Core's preserve operation and must leave the stored record unchanged.
	legacy := legacyMCPConfig(masked.Records[0])
	if err := f.r.MCPUpsertConfigScope("global", legacy); err != nil {
		t.Fatal(err)
	}
	preserved, err := f.r.MCPConfigScopeView(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	if len(preserved.Records) != 1 || !preserved.Records[0].Env[envKey].Masked {
		t.Fatal("legacy masked save removed the stored secret")
	}

	// The typed path also accepts the masked record only as PreserveExisting, never as a literal.
	_, err = f.r.ApplyMCPConfigChange(ctx, DaemonMCPChange{
		Scope: "global", AttachmentID: preserved.AttachmentID, ExpectedDigest: preserved.ScopeDigest, ServerID: serverID,
		Record: &hostapi.MCPConfigRecordPatch{
			ServerID: serverID, Disabled: boolPtr(true), Env: map[string]hostapi.MCPConfigSecretPatch{envKey: {PreserveExisting: true}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	afterTyped, err := f.r.MCPConfigScopeView(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	if len(afterTyped.Records) != 1 || !afterTyped.Records[0].Env[envKey].Masked {
		t.Fatal("typed preserve save did not keep the masked secret record")
	}

	stale, err := f.r.ApplyMCPConfigChange(ctx, DaemonMCPChange{
		Scope: "global", AttachmentID: afterTyped.AttachmentID, ExpectedDigest: preserved.ScopeDigest, ServerID: serverID,
		Record: &hostapi.MCPConfigRecordPatch{ServerID: serverID, Disabled: boolPtr(true)},
	})
	if err == nil || stale.Persisted.Digest != "" || hostapi.CodeOf(err) != hostapi.CodePreconditionFailed {
		t.Fatalf("stale digest refusal = %v", err)
	}

	statuses, err := f.r.MCPStatuses(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := f.r.MCPTools(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range statuses {
		if status.ID == serverID && status.Running {
			t.Fatal("live status read started the MCP server")
		}
	}
	for _, tool := range tools {
		if tool.ServerID == serverID {
			t.Fatal("live tools read started or exposed the stopped MCP server")
		}
	}

	deleted, err := f.r.ApplyMCPConfigChange(ctx, DaemonMCPChange{
		Scope: "global", AttachmentID: afterTyped.AttachmentID, ExpectedDigest: afterTyped.ScopeDigest, ServerID: serverID,
	})
	if err != nil || deleted.Persisted.Digest == afterTyped.ScopeDigest {
		t.Fatalf("delete MCP record = %v", err)
	}
	final, err := f.r.MCPConfigScopeView(ctx, "global")
	if err != nil {
		t.Fatal(err)
	}
	if len(final.Records) != 0 {
		t.Fatalf("deleted MCP records = %d", len(final.Records))
	}
}

func stringPtr(value string) *string { return &value }
func boolPtr(value bool) *bool       { return &value }

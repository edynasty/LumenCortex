package hostapi

// Host API 1.1 (HP-P1C C3): the workspace tool policy. It is additive to the frozen v1 catalog: the
// v1.0 method names, DTOs, fixtures and schema bytes are unchanged, and these methods exist only on a
// server that negotiated the 1.1 minor and advertises their capabilities.
const (
	// MethodToolPolicyGet reads the workspace's effective tool policy.
	MethodToolPolicyGet = "tools.policy.get"
	// MethodToolPolicyUpdate replaces the workspace's disabled tool ids under a revision CAS.
	MethodToolPolicyUpdate = "tools.policy.update"

	// CapToolPolicyRead is the read capability of the tool policy.
	CapToolPolicyRead = "tools.policy.read.v1"
	// CapToolPolicyWrite is the mutation capability of the tool policy.
	CapToolPolicyWrite = "tools.policy.write.v1"
)

// Bounds of the tool policy wire. A policy that violates them is refused, never truncated.
const (
	// MaxToolPolicyDisabledToolIDs bounds one policy's disabled ids.
	MaxToolPolicyDisabledToolIDs = 512
	// MaxToolPolicyToolIDBytes bounds one tool id.
	MaxToolPolicyToolIDBytes = 128
)

// V11ToolPolicyCatalog is the Host API 1.1 tool-policy catalog. The integration layer appends it to
// Catalog(); the v1.0 catalog literal stays byte-identical.
func V11ToolPolicyCatalog() []Method {
	return []Method{
		{Name: MethodToolPolicyGet, Kind: KindQuery, Capability: CapToolPolicyRead, Request: "ToolPolicyRequest", Response: "ToolPolicyView", Idempotent: true, Since: "1.1"},
		{Name: MethodToolPolicyUpdate, Kind: KindCommand, Capability: CapToolPolicyWrite, Request: "UpdateToolPolicyRequest", Response: "ToolPolicyView", Idempotent: false, Since: "1.1"},
	}
}

// ToolPolicyRequest reads the workspace's tool policy.
type ToolPolicyRequest struct {
	Scope Scope `json:"scope"`
}

// ToolPolicyView is the workspace's effective tool policy. DisabledToolIDs only ever remove tools from
// a run: a policy cannot grant one. Source says where the policy came from: "default" (no policy and
// no imported file), "legacy" (read from the Desktop file, deny-only, not yet imported) or "core"
// (Core's own record). LegacyPath is workspace-relative and empty when no Desktop file was superseded;
// LegacyChanged reports that file no longer matches what Core recorded, so updates are refused until
// the two writers are reconciled.
type ToolPolicyView struct {
	Revision        int64    `json:"revision"`
	DisabledToolIDs []string `json:"disabledToolIds"`
	Source          string   `json:"source"`
	LegacyPath      string   `json:"legacyPath,omitempty"`
	LegacyDigest    string   `json:"legacyDigest,omitempty"`
	LegacyChanged   bool     `json:"legacyChanged,omitempty"`
}

// UpdateToolPolicyRequest replaces the workspace's disabled tool ids. ExpectedRevision is the revision
// the client read from ToolPolicyView; a changed revision is PRECONDITION_FAILED and nothing is
// written. DisabledToolIDs is the complete new set (send [] to re-enable everything).
// The request carries no actor, approval or grant: the server derives its audit identity from the
// authenticated principal. It is not idempotent: after an unknown failure the client reads the policy
// again instead of resending.
type UpdateToolPolicyRequest struct {
	Scope            Scope    `json:"scope"`
	ExpectedRevision int64    `json:"expectedRevision"`
	DisabledToolIDs  []string `json:"disabledToolIds"`
}

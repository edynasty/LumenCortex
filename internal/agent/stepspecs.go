package agent

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/internal/workflow"
	"github.com/edynasty/LumenCortex/protocol"
)

// StepToolsInput describes the host grant. A workflow may narrow Allowlist at a step.
type StepToolsInput struct {
	Allowlist, Denylist []string
	Delegation          string
	Tasks               bool
	TaskAgents          []config.AgentInfo
	Claims              bool
	Interactive         bool
	Context             int               // physical context common to the run's routes; zero when unknown
	DenyMCPProvider     func(string) bool // capability-query filters are not workspace tool IDs
}

// ToolContext fixes one catalog for the whole run, not one per attempted
// model or working window. A budget default is not a known physical limit.
func ToolContext(models map[config.ModelRef]Model, primary config.ModelRef, failover []config.ModelRef) int {
	m := models[primary]
	if !m.ToolCalling || m.DefaultContext || m.Context <= 0 {
		return 0
	}
	limit := m.Context
	for _, ref := range failover {
		candidate, ok := models[ref]
		if !ok {
			return 0
		}
		if !candidate.ToolCalling {
			continue
		}
		if candidate.DefaultContext || candidate.Context <= 0 {
			return 0
		}
		limit = min(limit, candidate.Context)
	}
	return limit
}

const toolProbe = "probe"

func probeSpec() protocol.ToolSpec {
	return protocol.ToolSpec{
		Name:        toolProbe,
		Description: "Mark an investigation for possible folding, once per turn: open with goal; close the latest with outcome and optional finding.",
		Permission:  "read",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":  map[string]any{"type": "string", "enum": []string{"open", "close"}},
				"goal":    map[string]any{"type": "string"},
				"outcome": map[string]any{"type": "string", "enum": []string{"refuted", "abandoned", "confirmed"}},
				"finding": map[string]any{"type": "string"},
			},
			"required":             []string{"action"},
			"additionalProperties": false,
		},
	}
}

// restriction also applies to extension methods, which have no top-level spec.
func (in StepToolsInput) restriction(name string) string {
	if in.Allowlist != nil && !slices.Contains(in.Allowlist, name) {
		return ToolReasonAllowlist
	}
	if slices.ContainsFunc(in.Denylist, func(s string) bool { return protocol.CanonicalToolName(strings.TrimSpace(s)) == name }) {
		return ToolReasonDenylist
	}
	return ""
}

// StepTool is one registered, task or delegation tool and its admission decision.
type StepTool struct {
	Spec     protocol.ToolSpec
	Source   string
	Included bool
	Reason   string // empty when included
	// Presentation must not follow mutable MCP permission hints. Admission,
	// execution evidence and reports always use Spec.Permission instead.
	registeredPermission string
}

const (
	ToolReasonPolicy       = "policy"
	ToolReasonAllowlist    = "allowlist"
	ToolReasonDenylist     = "denylist"
	ToolReasonDelegation   = "delegation"
	ToolReasonVerification = "verification"
	ToolReasonInteraction  = "interaction"
)

// ToolCatalog includes tools withheld by policy, with their origin.
type ToolCatalog interface {
	Tools
	Catalog() []toolset.CatalogTool
}

func workUnitToolsEnabled(tools Tools) bool {
	gate, ok := tools.(interface{ WorkUnitToolsEnabled() bool })
	return !ok || gate.WorkUnitToolsEnabled()
}

// resolveStepTools makes one policy observation for all three views. In particular,
// Catalog describes registration, not an MCP server's current effective permission.
func resolveStepTools(tools Tools, in StepToolsInput) []StepTool {
	visible := tools.Specs(nil)
	grant := grantFor(in.Delegation, in.Tasks)
	entries := make([]StepTool, 0, len(visible)+9)
	bashReason, reader := ToolReasonPolicy, -1
	add := func(spec protocol.ToolSpec, source, reason string) {
		name := spec.Name
		if id, ok := strings.CutPrefix(source, "mcp:"); ok && in.DenyMCPProvider != nil && in.DenyMCPProvider(id) {
			reason = ToolReasonDenylist
		}
		if reason == "" {
			reason = in.restriction(name)
		}
		switch name {
		case protocol.ToolBash:
			bashReason = reason
		case toolset.ToolReadOutput:
			reader = len(entries)
		}
		entries = append(entries, StepTool{Spec: spec, Source: source, Included: reason == "", Reason: reason})
	}
	if catalog, ok := tools.(ToolCatalog); ok {
		byName := make(map[string]protocol.ToolSpec, len(visible))
		for _, spec := range visible {
			byName[spec.Name] = spec
		}
		for _, entry := range catalog.Catalog() {
			if spec, ok := byName[entry.Spec.Name]; ok {
				add(spec, entry.Source, "")
				if spec.Permission != entry.Spec.Permission && strings.HasPrefix(spec.Name, "mcp__") {
					entries[len(entries)-1].registeredPermission = entry.Spec.Permission
				}
			} else {
				add(entry.Spec, entry.Source, ToolReasonPolicy)
			}
		}
	} else {
		for _, spec := range visible {
			add(spec, "builtin", "")
		}
	}
	if reader >= 0 && entries[reader].Included && bashReason != "" {
		entries[reader].Included, entries[reader].Reason = false, bashReason
	}
	// Only a private Bot run can supply these schemas. Their operations
	// commit inside the loop's result transaction, never via Set.Execute.
	if private, ok := tools.(sentinelCatalog); ok {
		for _, spec := range private.SentinelSpecs() {
			add(spec, "builtin", "")
		}
	}
	// Work units execute inside the loop, but their schemas follow the same
	// admission snapshot as the toolset, including in reports and replay.
	if workUnitToolsEnabled(tools) {
		for _, spec := range workUnitToolSpecs() {
			add(spec, "task", "")
		}
	}
	for _, spec := range taskToolSpecs() {
		var reason string
		switch {
		case spec.Name == toolClaimWrite && !in.Claims && !slices.Contains(in.Allowlist, toolClaimWrite):
			reason = ToolReasonVerification
		case spec.Name == toolReferenceSuggest && !in.Interactive:
			reason = ToolReasonInteraction
		}
		add(spec, "task", reason)
	}
	if in.Context >= 32_000 {
		add(probeSpec(), "task", "")
	}
	var reason string
	if grant == DelegationNone || (in.TaskAgents != nil && len(in.TaskAgents) == 0) {
		reason = ToolReasonDelegation
	}
	add(delegationSpec(grant, in.TaskAgents), "delegation", reason)
	return entries
}

type actionOffer struct {
	included []StepTool
	deferred []protocol.ToolSpec
}

// ForAction checks prospective reachability from the same policy snapshot as
// dispatch. Only included tools can be called in the answering batch.
func (in StepToolsInput) ForAction(tools Tools, wf *workflow.Runtime, selected ...string) (StepToolsInput, actionOffer, error) {
	if wf != nil {
		in.Allowlist = wf.EffectiveAllowlist(in.Allowlist)
	}
	included, deferred := stepOffer(tools, in, selected)
	offer := actionOffer{included, deferred}
	if wf == nil || wf.CanFinish() {
		return in, offer, nil
	}
	has := func(name string) bool {
		_, ok := slices.BinarySearchFunc(included, name, func(t StepTool, name string) int {
			return strings.Compare(t.Spec.Name, name)
		})
		return ok
	}
	var methods []string
	canUseExtension := func(name string) bool {
		if methods == nil {
			if registry, ok := tools.(interface{ ExtensionMethods() []string }); ok {
				methods = registry.ExtensionMethods()
			}
		}
		return slices.ContainsFunc(methods, func(method string) bool {
			return (name == toolset.ToolUseExtension || name == method) && in.restriction(method) == ""
		})
	}
	// A replay reports only its inner calls. Even a gateway describe is
	// denied unless the current action grants at least one method.
	observable := func(name string) bool {
		return name != toolApplyExperience && name != toolSelectMCP && (name != toolset.ToolUseExtension || canUseExtension(name))
	}
	discoverable := len(deferred) > 0 && has(toolSelectMCP)
	if !discoverable && !slices.ContainsFunc(included, func(t StepTool) bool { return observable(t.Spec.Name) }) {
		return in, actionOffer{}, fmt.Errorf("workflow action %q needs evidence but has no available tools", wf.CurrentAction)
	}
	err := wf.CheckProgress(func(name string) bool {
		if has(name) || discoverable && containsTool(deferred, name) {
			return observable(name)
		}
		return has(toolset.ToolUseExtension) && canUseExtension(name)
	})
	return in, offer, err
}

// StepSpecs is the authority ceiling for recovery and exact Experience actions.
// Deferring a schema does not revoke the underlying native capability.
func StepSpecs(tools Tools, in StepToolsInput) []protocol.ToolSpec {
	all := resolveStepTools(tools, in)
	out := make([]protocol.ToolSpec, 0, len(all))
	for _, entry := range all {
		if entry.Included {
			out = append(out, entry.Spec)
		}
	}
	return out
}

// StepTools reports a new run's offer, including why every other tool is absent.
func StepTools(tools Tools, in StepToolsInput) []StepTool {
	out := resolveStepTools(tools, in)
	sort.Slice(out, func(i, j int) bool { return out[i].Spec.Name < out[j].Spec.Name })
	// An explicit (including workflow-narrowed) allowlist already names the
	// exact native schema set. Never synthesize another tool into that grant.
	mode, ok := tools.(interface{ MCPDirect() bool })
	if in.Allowlist != nil || (ok && mode.MCPDirect()) {
		return out
	}
	return discloseMCP(out, in)
}

// IncludedStepTools is the provider view, including source metadata for projection.
func IncludedStepTools(tools Tools, in StepToolsInput) []StepTool {
	return slices.DeleteFunc(StepTools(tools, in), func(t StepTool) bool { return !t.Included })
}

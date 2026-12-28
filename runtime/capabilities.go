package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/mcptemplates"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// The capability registry (ADR-0021) is the one view of everything a run could be offered: Core's
// built-in tools, the optional language-server tools, and the tools of every configured MCP server
// (remote or local). It is computed from configuration, the environment and the tool catalogs a
// previous start recorded, so listing it never starts a process.
//
// Every entry goes through the same execution path as before — the permission gate, the tool
// deadline and the tool events — because the registry describes tools, it does not run them.

// Sources a capability can come from.
const (
	// SourceBuiltin tools are compiled into Core.
	SourceBuiltin = "builtin"
	// SourceCoreOptional tools need something attached: the language-server tools (LSP).
	SourceCoreOptional = "core-optional"
	// SourceMCP tools come from a remote MCP server.
	SourceMCP = "mcp"
	// SourceLocalAdapter tools come from a local process or a local socket (a stdio MCP server, a
	// Unix-socket daemon): the third-party code runs beside Core in its own process.
	SourceLocalAdapter = "local-adapter"
)

// Availability states. They are computed without starting anything.
const (
	// AvailabilityAvailable: the tool can be offered now.
	AvailabilityAvailable = "available"
	// AvailabilityDisabled: the user disabled the entry.
	AvailabilityDisabled = "disabled"
	// AvailabilityNeedsConfiguration: a referenced environment variable is unset, a binary is missing
	// or a local endpoint is not there.
	AvailabilityNeedsConfiguration = "needs-configuration"
	// AvailabilityUntrusted: the entry comes from the project configuration of an untrusted workspace.
	AvailabilityUntrusted = "untrusted"
	// AvailabilityError: the last start or call failed; LastError says why.
	AvailabilityError = "error"
)

// CapabilityAvailability says whether a tool can be offered now, and why not.
type CapabilityAvailability struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// CapabilityRequirements is what an entry needs before it can be used, from configuration and the
// environment only.
type CapabilityRequirements struct {
	MissingEnv       []string `json:"missingEnv,omitempty"`
	MissingBinary    string   `json:"missingBinary,omitempty"`
	MissingEndpoint  string   `json:"missingEndpoint,omitempty"`
	NeedsTrust       bool     `json:"needsTrust,omitempty"`
	NeedsLanguageSrv bool     `json:"needsLanguageServer,omitempty"`
}

// Empty reports whether nothing is missing.
func (r CapabilityRequirements) Empty() bool {
	return len(r.MissingEnv) == 0 && r.MissingBinary == "" && r.MissingEndpoint == "" && !r.NeedsTrust && !r.NeedsLanguageSrv
}

// CapabilityConstraints are the limits the tool runs under: the same ones the runtime enforces.
type CapabilityConstraints struct {
	// TimeoutSeconds bounds one call; 0 means the runtime default for the source.
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`
	// IdleTimeoutSeconds stops the providing process after that long without a call.
	IdleTimeoutSeconds int `json:"idleTimeoutSeconds,omitempty"`
	MaxConcurrentCalls int `json:"maxConcurrentCalls,omitempty"`
	MaxResultBytes     int `json:"maxResultBytes,omitempty"`
	// MutatesWorkspace reports that a call may change the workspace.
	MutatesWorkspace bool `json:"mutatesWorkspace"`
	// RequiresApproval reports that the call needs the permission gate to admit it (exec).
	RequiresApproval bool `json:"requiresApproval"`
}

// Capability is one tool a run could be offered, with where it comes from and whether it can be used
// now. Several capabilities may share one Capability value: the same job can have several sources.
type Capability struct {
	ToolID      string `json:"toolId"`
	DisplayName string `json:"displayName"`
	// Source is builtin, core-optional, mcp or local-adapter.
	Source string `json:"source"`
	// Provider names the server, template or subsystem the tool comes from; "" for built-in tools.
	Provider string `json:"provider,omitempty"`
	// Capability is the semantic job the tool does ("repo.read", "web.search", "browser.control", …).
	Capability   string                 `json:"capability"`
	Permission   string                 `json:"permission"`
	Enabled      bool                   `json:"enabled"`
	Availability CapabilityAvailability `json:"availability"`
	// ExecutionConstraints and ConfigRequirements say what a call costs and what is missing.
	ExecutionConstraints CapabilityConstraints  `json:"executionConstraints"`
	ConfigRequirements   CapabilityRequirements `json:"configRequirements"`
	LastError            string                 `json:"lastError,omitempty"`
	// DisabledReason names what switched the entry off: "user", "denylist" or "trust".
	DisabledReason string `json:"disabledReason,omitempty"`
	// Template is the MCP template the entry came from, when one was used.
	Template string `json:"template,omitempty"`
}

// CapabilityQuery narrows the registry view.
type CapabilityQuery struct {
	// SessionID resolves the workspace a session runs in; empty uses the Engine workspace.
	SessionID string
	// Allowlist limits the host's offered tool names; nil is unrestricted, empty offers none.
	Allowlist []string
	// Denylist names tool ids or providers the caller does not want; a match reports Enabled=false
	// with DisabledReason "denylist" rather than removing the entry, so the view stays complete.
	Denylist []string
	// Capability keeps only entries of that semantic capability.
	Capability string
	// Verification and Review are the host's options for the run the catalog describes; claim_write is
	// listed only when that run would offer it.
	Verification *VerificationOptions
	Review       *ReviewOptions
}

// offersClaims reports whether the run the query describes is offered claim_write.
func (q CapabilityQuery) offersClaims() bool {
	review := q.Review != nil && q.Review.Enabled
	return review || verificationVerifierWanted(q.Verification, review) || slices.Contains(q.Allowlist, "claim_write")
}

// Provider filters are a query feature. A disabled workspace tool ID never
// disables a provider that happens to have the same name.
func (q CapabilityQuery) deniesProvider(id string) bool {
	return id != "" && slices.ContainsFunc(q.Denylist, func(s string) bool { return strings.TrimSpace(s) == id })
}

// Capabilities lists every tool a run could be offered in the query's workspace, without starting a
// server or a language server. It is the single view a host shows and a run is drawn from.
func (e *Engine) Capabilities(ctx context.Context, query CapabilityQuery) ([]Capability, error) {
	workspace, err := e.lspWorkspace(ctx, query.SessionID)
	if err != nil {
		return nil, err
	}
	view, err := e.catalogTools(ctx, workspace, query, true)
	if err != nil {
		return nil, err
	}
	denied := map[string]bool{}
	for _, name := range view.grant.Denylist {
		denied[protocol.CanonicalToolName(strings.TrimSpace(name))] = true
	}
	out := e.builtinCapabilities(view)
	if view.lsp != nil {
		out = append(out, e.lspCapabilities(view, denied)...)
	}
	if view.plan.registry != nil || view.plan.clientMCP != nil {
		external, err := mcpCapabilities(view.plan, denied)
		if err != nil {
			return nil, err
		}
		out = append(out, external...)
	}
	for i := range out {
		if !out[i].Enabled || out[i].Source == SourceBuiltin {
			continue
		}
		switch {
		case query.deniesProvider(out[i].Provider):
			out[i].Enabled, out[i].DisabledReason = false, "denylist"
		case view.grant.Allowlist != nil && !slices.Contains(view.grant.Allowlist, out[i].ToolID):
			out[i].Enabled, out[i].DisabledReason = false, "allowlist"
		case view.plan.policy == toolset.PolicyReadOnly && out[i].Permission != "read":
			out[i].Enabled, out[i].DisabledReason = false, "policy"
		}
	}
	if query.Capability != "" {
		filtered := out[:0]
		for _, capability := range out {
			if capability.Capability == query.Capability {
				filtered = append(filtered, capability)
			}
		}
		out = filtered
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		return out[i].ToolID < out[j].ToolID
	})
	return out, nil
}

// Keep disabled entries visible to the host, but never invent a missing controller.
func (e *Engine) builtinCapabilities(view catalogView) []Capability {
	out := make([]Capability, 0, len(view.entries))
	shellTimeout, _ := toolset.ShellTimeouts(view.execution, e.jobs != nil)
	for _, tool := range view.entries {
		if !tool.Included && tool.Reason != agent.ToolReasonAllowlist && tool.Reason != agent.ToolReasonDenylist {
			continue
		}
		if tool.Source == "lsp" || tool.Source == "mcp" || strings.HasPrefix(tool.Source, "mcp:") {
			continue
		}
		spec := tool.Spec
		constraints := CapabilityConstraints{
			MutatesWorkspace: spec.MutatesWorkspace,
			RequiresApproval: spec.Permission == "exec",
		}
		if spec.Name == protocol.ToolBash {
			constraints.TimeoutSeconds = int(shellTimeout / time.Second)
		}
		capability := Capability{
			ToolID:               spec.Name,
			DisplayName:          displayName(spec.Name),
			Source:               SourceBuiltin,
			Capability:           builtinCapability(spec.Name),
			Permission:           spec.Permission,
			Enabled:              tool.Included,
			DisabledReason:       tool.Reason,
			Availability:         CapabilityAvailability{State: AvailabilityAvailable},
			ExecutionConstraints: constraints,
		}
		out = append(out, capability)
	}
	return out
}

type catalogView struct {
	plan      toolPlan
	grant     agent.StepToolsInput
	entries   []agent.StepTool
	lsp       *config.LSP
	execution config.Execution
}

// Reports must still work without a configured model. Resolve the same route
// as Start without binding clients; an unknown route grants no optional schema.
func (e *Engine) catalogToolContext(ctx context.Context, cfg *config.Config, row session.Session, requested string, child bool, launch *session.ChildLaunchContract) int {
	var plan *modelPlan
	var err error
	if child {
		if launch == nil {
			return 0
		}
		if launch.Source != "" && launch.Source != cfg.Effective().ActiveSource {
			cfg, err = config.LoadSource(e.workspace, launch.Source)
			if err != nil {
				return 0
			}
		}
		plan, err = e.originalChildPlan(ctx, cfg, launch)
	} else {
		plan, err = resolveModelPlan(cfg, startRequest{
			agent: requested, storedAgent: row.AgentID, defaultAgent: config.AgentDefault,
			storedModel: config.ModelRef(row.ModelRef),
		})
	}
	if err != nil {
		return 0
	}
	return agent.ToolContext(plan.models, plan.session, plan.failover)
}

// The registry reports the host's maximum grant. Schema cost describes the
// same host without isolated delegation. Neither starts a supervisor or server.
func (e *Engine) catalogTools(ctx context.Context, workspace string, query CapabilityQuery, delegation bool) (catalogView, error) {
	cfg, err := config.Load(e.workspace)
	if err != nil {
		return catalogView{}, err
	}
	deny, err := e.toolDenylist(ctx, query.Denylist)
	if err != nil {
		return catalogView{}, err
	}
	eff := cfg.Effective()
	prompt := assemblePrompt(promptInput{workspace: e.workspace, globalDir: eff.GlobalDir, trusted: eff.Trusted, skills: e.skillRegistry.WithConfig(eff.Skills)})
	plan := toolPlan{cfg: cfg, workspace: workspace, sessionID: query.SessionID, policy: toolset.PolicyFull,
		trusted: eff.Trusted, skills: newSkillReader(prompt.Skills.Eligible)}
	in := agent.StepToolsInput{Allowlist: protocol.CanonicalToolNames(query.Allowlist), Denylist: deny, Claims: query.offersClaims(), DenyMCPProvider: query.deniesProvider}
	var row session.Session
	var contract *session.ChildLaunchContract
	if query.SessionID != "" {
		if !config.Enabled(eff.Features.WorkUnits, true) {
			state, err := e.loadTaskState(ctx, query.SessionID)
			if err != nil {
				return catalogView{}, err
			}
			plan.workUnits = state.Workflow != nil || state.WorkUnits != nil
		}
		relation, err := e.store.ParentRelation(ctx, query.SessionID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return catalogView{}, err
		}
		if err == nil {
			plan.parentID, plan.policy = relation.ParentSessionID, toolset.PolicyReadOnly
			if relation.Kind == RelationExecution {
				plan.policy = toolset.PolicyWorkspace
			}
			contract, err = e.store.ChildLaunch(ctx, query.SessionID)
			if err != nil {
				return catalogView{}, err
			}
			if contract != nil {
				in.Allowlist = boundChildTools(in.Allowlist, childToolCeiling(contract, eff.Features))
				in.Denylist = sortedUnion(in.Denylist, contract.Deny)
				plan.policy = agent.CapPolicy(plan.policy, contract.Policy)
			}
		} else {
			row, err = e.store.Get(ctx, query.SessionID)
			if err != nil {
				return catalogView{}, err
			}
		}
	}
	in.Context = e.catalogToolContext(ctx, cfg, row, "", plan.parentID != "", contract)
	in.Interactive = plan.parentID == "" && e.agentRunnerRef() != nil
	if in.Interactive && config.Enabled(eff.Features.Subagents, true) {
		plan.subagents, plan.spawnAgents = reportSubagents{}, eff.DelegationAgents(config.AgentInfo.SpawnEligible)
		if delegation {
			in.Delegation, in.Tasks = agent.DelegationIsolated, true
			in.TaskAgents = eff.DelegationAgents(config.AgentInfo.TaskEligible)
		}
	}
	plan.allow, plan.deny = in.Allowlist, in.Denylist
	tools, err := e.previewTools(ctx, &plan)
	if err != nil {
		return catalogView{}, err
	}
	view := catalogView{plan: plan, grant: in, entries: agent.StepTools(tools, in), execution: eff.Execution}
	if config.Enabled(eff.Features.LSP, true) {
		settings := eff.LSP
		view.lsp = &settings
	}
	return view, nil
}

// lspCapabilities lists the language-server tools. They are core-optional: the specs exist always, a
// run is offered them when a configured server can serve the workspace (its command is on PATH and the
// workspace holds a file or a marker of its language) and the workspace is trusted, the server starting
// on the first call; in an untrusted workspace only while a server the host started runs (ADR-0013).
func (e *Engine) lspCapabilities(view catalogView, denied map[string]bool) []Capability {
	available := slices.ContainsFunc(view.entries, func(t agent.StepTool) bool { return t.Source == "lsp" })
	// Only probe a higher trust level to explain a withheld catalog.
	blockedByTrust := false
	if !available && !view.plan.trusted {
		access := e.lspForRun(view.plan.workspace, true, *view.lsp, view.execution)
		blockedByTrust = access != nil && access.Available()
	}
	specs := toolset.LSPSpecs()
	out := make([]Capability, 0, len(specs))
	for _, spec := range specs {
		capability := Capability{
			ToolID:      spec.Name,
			DisplayName: displayName(spec.Name),
			Source:      SourceCoreOptional,
			Provider:    "lsp",
			Capability:  "code.intelligence",
			Permission:  spec.Permission,
			Enabled:     available,
			Availability: CapabilityAvailability{
				State: AvailabilityNeedsConfiguration,
			},
			ExecutionConstraints: CapabilityConstraints{RequiresApproval: spec.Permission == "exec"},
			ConfigRequirements:   CapabilityRequirements{NeedsLanguageSrv: true},
		}
		switch {
		case available:
			capability.Availability = CapabilityAvailability{State: AvailabilityAvailable}
			capability.ConfigRequirements = CapabilityRequirements{}
		case blockedByTrust:
			capability.Availability = CapabilityAvailability{State: AvailabilityUntrusted,
				Detail: "the workspace is not trusted (ADR-0013): a run starts no language server, and none the host started is running"}
			capability.ConfigRequirements = CapabilityRequirements{NeedsTrust: true}
			capability.DisabledReason = "trust"
		default:
			capability.Availability.Detail = "no configured language server can serve a file in this workspace (lsp.servers, PATH)"
			capability.DisabledReason = "unavailable"
		}
		if denied[spec.Name] {
			capability.Enabled = false
			capability.DisabledReason = "denylist"
		}
		out = append(out, capability)
	}
	return out
}

// mcpCapabilities lists the tools of every configured server, including a template's expected tools
// before the server was ever started. Nothing here starts a process.
func mcpCapabilities(plan toolPlan, denied map[string]bool) ([]Capability, error) {
	engine, client, workspace := plan.registry, plan.clientMCP, plan.workspace
	tools, _, err := engine.AgentToolsWithClient(workspace, client)
	if err != nil {
		return nil, err
	}
	byServer := map[string][]MCPAgentTool{}
	for _, tool := range tools {
		byServer[tool.ServerID] = append(byServer[tool.ServerID], tool)
	}
	var states []mcp.ServerState
	var configs []mcp.Config
	if engine != nil {
		states, err = engine.States(workspace)
		if err != nil {
			return nil, err
		}
		configs = engine.Configs()
	}
	configByID := make(map[string]MCPConfig, len(configs))
	for _, cfg := range configs {
		configByID[cfg.ID] = cfg
	}
	if client != nil {
		// Report only resolved client bindings, never predictions, client
		// literals or startup diagnostics. A disabled engine ID may yield to
		// the client; it must not contribute a second, conflicting row.
		guest := func(id string) bool { list := byServer[id]; return len(list) > 0 && list[0].FromClient }
		states = slices.DeleteFunc(states, func(s mcp.ServerState) bool { return guest(s.ID) })
		for _, cfg := range client.Configs() {
			if !guest(cfg.ID) {
				continue
			}
			configByID[cfg.ID] = cfg
			states = append(states, mcp.ServerState{ID: cfg.ID, Enabled: true, Tools: len(byServer[cfg.ID])})
		}
	}
	// Template rows are predictions, not authority. An ambiguous alias must
	// not reappear through Include when AgentTools omitted the entire group.
	predicted := make(map[string]int)
	for _, cfg := range configs {
		if !cfg.HostOnly && len(byServer[cfg.ID]) == 0 {
			for _, name := range cfg.Include {
				predicted[mcp.AgentToolName(cfg.ID, name)]++
			}
		}
	}
	for _, tool := range tools {
		delete(predicted, tool.Name)
	}
	out := make([]Capability, 0, len(tools)+len(states))
	for _, state := range states {
		cfg := configByID[state.ID]
		source := mcpSource(cfg)
		capabilityName := mcpCapability(cfg)
		availability := mcpAvailability(state)
		constraints := CapabilityConstraints{
			TimeoutSeconds:     effectiveCallTimeout(cfg),
			IdleTimeoutSeconds: effectiveIdleTimeout(cfg),
			MaxConcurrentCalls: effectiveConcurrency(cfg),
			MaxResultBytes:     effectiveResultBytes(cfg),
		}
		requirements := CapabilityRequirements{
			MissingEnv:      state.Requirements.MissingEnv,
			MissingBinary:   state.Requirements.MissingBinary,
			MissingEndpoint: state.Requirements.MissingEndpoint,
			NeedsTrust:      state.Requirements.NeedsTrust && state.BlockedByTrust,
		}
		base := Capability{
			Source:               source,
			Provider:             state.ID,
			Capability:           capabilityName,
			Enabled:              state.Enabled && !state.BlockedByTrust,
			Availability:         availability,
			ExecutionConstraints: constraints,
			ConfigRequirements:   requirements,
			LastError:            state.LastError,
			Template:             cfg.Template,
		}
		if state.BlockedByTrust {
			base.DisabledReason = "trust"
		} else if !state.Enabled {
			base.DisabledReason = "user"
		}
		listed := byServer[state.ID]
		if len(listed) == 0 {
			if cfg.HostOnly || len(cfg.Include) == 0 {
				continue
			}
			// Keep disabled/untrusted configuration rows visible as such.
			// An enabled server with a known catalog must never fall back to a guess.
			if base.Enabled && (state.Running || state.Tools > 0 || len(engine.ServerTools(workspace, state.ID)) != 0) {
				continue
			}
			// A server whose catalog was never discovered still contributes a row per configured tool,
			// so a host can show what enabling it would offer.
			for _, name := range cfg.Include {
				entry := base
				entry.ToolID = mcp.AgentToolName(state.ID, name)
				if predicted[entry.ToolID] != 1 {
					continue
				}
				entry.DisplayName = name
				entry.Permission = mcp.PermissionExec
				if override, ok := cfg.Tools[name]; ok && override.Permission != "" {
					entry.Permission = override.Permission
				}
				// The name comes from the configured include list; the server has not been started, so
				// its own description and schema are not known yet. A host shows that, not a guess.
				entry.Availability = availability
				if availability.State == AvailabilityAvailable {
					entry.Availability.Detail = "tool list not yet discovered: the server has not been started"
				}
				entry.ExecutionConstraints.RequiresApproval = entry.Permission == "exec"
				entry = applyDenylist(entry, denied)
				out = append(out, entry)
			}
			continue
		}
		for _, tool := range listed {
			entry := base
			entry.ToolID = tool.Name
			entry.DisplayName = tool.ToolName
			entry.Permission = tool.Permission
			entry.ExecutionConstraints.RequiresApproval = tool.Permission == "exec"
			if entry.Availability.State == AvailabilityAvailable && tool.ToolSource == mcp.ToolSourceCache {
				entry.Availability.Detail = "tool list from the catalog an earlier start recorded"
			}
			entry = applyDenylist(entry, denied)
			out = append(out, entry)
		}
	}
	return out, nil
}

func applyDenylist(capability Capability, denied map[string]bool) Capability {
	if denied[capability.ToolID] {
		capability.Enabled = false
		capability.DisabledReason = "denylist"
	}
	return capability
}

// mcpSource classifies a server: a local process or socket is a local adapter, a remote endpoint is an
// MCP server. The distinction matters for what a host tells the user about isolation.
func mcpSource(cfg MCPConfig) string {
	if cfg.Transport == "" || cfg.Transport == mcp.TransportStdio {
		return SourceLocalAdapter
	}
	if strings.HasPrefix(strings.TrimSpace(cfg.URL), "unix://") {
		return SourceLocalAdapter
	}
	return SourceMCP
}

// mcpCapability is the semantic capability a server provides: its template's, else a generic one.
func mcpCapability(cfg MCPConfig) string {
	if cfg.Template != "" {
		if template, ok := mcptemplates.Get(cfg.Template); ok && template.Capability != "" {
			return template.Capability
		}
	}
	return "mcp.tools"
}

func mcpAvailability(state mcp.ServerState) CapabilityAvailability {
	switch {
	case state.BlockedByTrust:
		return CapabilityAvailability{State: AvailabilityUntrusted, Detail: "the workspace is not trusted (ADR-0013)"}
	case !state.Enabled:
		return CapabilityAvailability{State: AvailabilityDisabled, Detail: "disabled in mcp.json"}
	case state.Requirements.MissingBinary != "":
		return CapabilityAvailability{State: AvailabilityNeedsConfiguration, Detail: "command not found: " + state.Requirements.MissingBinary}
	case state.Requirements.MissingEndpoint != "":
		return CapabilityAvailability{State: AvailabilityNeedsConfiguration, Detail: "endpoint is not there: " + state.Requirements.MissingEndpoint}
	case len(state.Requirements.MissingEnv) > 0:
		return CapabilityAvailability{State: AvailabilityNeedsConfiguration, Detail: "environment variable not set: " + strings.Join(state.Requirements.MissingEnv, ", ")}
	case state.LastError != "":
		return CapabilityAvailability{State: AvailabilityError, Detail: state.LastError}
	default:
		return CapabilityAvailability{State: AvailabilityAvailable}
	}
}

func effectiveCallTimeout(cfg MCPConfig) int {
	if cfg.CallTimeoutSeconds > 0 {
		return cfg.CallTimeoutSeconds
	}
	return int(mcp.DefaultCallTimeout.Seconds())
}

func effectiveIdleTimeout(cfg MCPConfig) int {
	if cfg.IdleTimeoutSeconds > 0 {
		return cfg.IdleTimeoutSeconds
	}
	return int(mcp.DefaultIdleTimeout.Seconds())
}

func effectiveConcurrency(cfg MCPConfig) int {
	if cfg.MaxConcurrentCalls > 0 {
		return cfg.MaxConcurrentCalls
	}
	return mcp.DefaultMaxConcurrentCalls
}

func effectiveResultBytes(cfg MCPConfig) int {
	if cfg.MaxResultBytes > 0 {
		return cfg.MaxResultBytes
	}
	return mcp.MaxToolResultBytes
}

// builtinCapability is the semantic job of a built-in tool, by name.
func builtinCapability(name string) string {
	switch name {
	case "search_text", "find_files", "read_file", "list_dir":
		return "repo.read"
	case "write_file", "replace_in_file", "apply_patch", "edit_lines", "edit_go":
		return "repo.write"
	case protocol.ToolBash, toolset.ToolReadOutput, "job_status", "job_output", "job_wait", "job_cancel", "job_extend", "job_list":
		// The job tools act on the commands bash started in the background, read_output on their output.
		return "process.exec"
	case "read_thread", "recall", "read_skill", "read_knowledge", "select_mcp":
		return "context.read"
	case toolset.ToolUseExtension:
		return "agent.extension"
	case "notebook_list", "notebook_read", "notebook_update", "wakeup_schedule", "wakeup_cancel",
		"work_unit_list", "work_unit_create", "work_unit_update", "reference_suggest", "note_write", "note_remove", "probe":
		return "agent.state"
	case "spawn_subagent", "list_subagents", "wait_subagent", "resume_subagent", "task_inspect", "start_task":
		return "agent.delegation"
	default:
		return "repo.read"
	}
}

// displayName turns a tool id into a label a UI can show without its own table.
func displayName(toolID string) string {
	words := strings.Split(strings.ReplaceAll(toolID, "-", "_"), "_")
	for index, word := range words {
		if word == "" {
			continue
		}
		words[index] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}

// SetCapabilityEnabled turns one capability on or off through the state that already owns it: an MCP
// tool edits its server's include list in the scope it came from, and nothing else is switchable —
// built-in tools are compiled in and the language-server tools follow the language server.
func (e *Engine) SetCapabilityEnabled(ctx context.Context, toolID string, enabled bool) error {
	if e.mcpRegistry == nil {
		return errors.New("capability is not switchable: no mcp registry")
	}
	workspace, err := e.lspWorkspace(ctx, "")
	if err != nil {
		return err
	}
	// Switching can re-enable an excluded tool. Resolve against the original
	// names (including excluded entries), never the first matching alias.
	type target struct{ id, scope, name string }
	var match, guess target
	var guesses int
	for _, cfg := range e.mcpRegistry.Configs() {
		recovered, ok := strings.CutPrefix(toolID, mcp.AgentToolPrefix(cfg.ID))
		if !ok || recovered == "" || cfg.HostOnly {
			continue
		}
		catalog := e.mcpRegistry.ServerTools(workspace, cfg.ID)
		var raw string
		for _, tool := range catalog {
			if mcp.AgentToolName(cfg.ID, tool.Name) != toolID {
				continue
			}
			if raw != "" || tool.Name == "" {
				return fmt.Errorf("ambiguous MCP capability %q", toolID)
			}
			raw = tool.Name
		}
		for _, name := range cfg.Include {
			if mcp.AgentToolName(cfg.ID, name) == toolID {
				if raw != "" && raw != name {
					return fmt.Errorf("ambiguous MCP capability %q", toolID)
				}
				raw = name
			}
		}
		if raw != "" {
			if match.id != "" {
				return fmt.Errorf("ambiguous MCP capability %q", toolID)
			}
			match = target{cfg.ID, cfg.Scope, raw}
		} else if len(catalog) == 0 && mcp.AgentToolName(cfg.ID, recovered) == toolID {
			// Preserve the undiscovered-server fallback only for a unique prefix.
			guess = target{cfg.ID, cfg.Scope, recovered}
			guesses++
		}
	}
	if match.id == "" {
		if guesses != 1 {
			return fmt.Errorf("capability %q does not identify a unique MCP tool", toolID)
		}
		match = guess
	}
	return e.setMCPToolIncluded(match.id, match.scope, match.name, enabled, workspace)
}

// setMCPToolIncluded adds or removes one tool from a server's include list. An empty include list means
// "every tool", so disabling one tool there first materialises the list from the server's catalog.
func (e *Engine) setMCPToolIncluded(serverID, scope, toolName string, enabled bool, workspace string) error {
	configs, err := e.mcpRegistry.ConfigsScope(scope)
	if err != nil {
		return err
	}
	var target *MCPConfig
	for index := range configs {
		if configs[index].ID == serverID {
			target = &configs[index]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("mcp server %q is not configured in scope %s", serverID, scope)
	}
	include := append([]string(nil), target.Include...)
	if enabled {
		if len(include) == 0 {
			return nil
		}
		for _, name := range include {
			if name == toolName {
				return nil
			}
		}
		include = append(include, toolName)
		sort.Strings(include)
	} else {
		if len(include) == 0 {
			// Materialise raw names, including ambiguous ones. Dropping them
			// could silently give a peer sole ownership of a previously blocked alias.
			for _, tool := range e.mcpRegistry.ServerTools(workspace, serverID) {
				include = append(include, tool.Name)
			}
			sort.Strings(include)
		}
		kept := include[:0]
		for _, name := range include {
			if name != toolName {
				kept = append(kept, name)
			}
		}
		include = kept
		if len(include) == 0 {
			return fmt.Errorf("refusing to leave mcp server %q with no tools; disable the server instead", serverID)
		}
	}
	updated := *target
	updated.Include = include
	if err := e.mcpRegistry.UpsertScope(scope, updated); err != nil {
		return err
	}
	e.events.publish("capability.changed", "", map[string]any{
		"serverId": serverID,
		"tool":     toolName,
		"enabled":  enabled,
		"scope":    scope,
	})
	return nil
}

// SetMCPServerEnabled enables or disables one configured server in its scope. It is the coarse switch
// a Plugins page offers next to the per-tool one, and it keeps the server's configuration intact.
func (e *Engine) SetMCPServerEnabled(ctx context.Context, scope, serverID string, enabled bool) error {
	if e.mcpRegistry == nil {
		return errors.New("mcp registry is unavailable")
	}
	configs, err := e.mcpRegistry.ConfigsScope(scope)
	if err != nil {
		return err
	}
	for _, cfg := range configs {
		if cfg.ID != serverID {
			continue
		}
		cfg.Disabled = !enabled
		if err := e.mcpRegistry.UpsertScope(scope, cfg); err != nil {
			return err
		}
		e.events.publish("capability.changed", "", map[string]any{
			"serverId": serverID,
			"enabled":  enabled,
			"scope":    scope,
		})
		return nil
	}
	return fmt.Errorf("mcp server %q is not configured in scope %s", serverID, scope)
}

// ToolSchemaCost is the byte cost of the initial tool offer by source. A page
// selected later in a run is priced on the actual candidate request instead.
type ToolSchemaCost struct {
	BuiltinBytes int            `json:"builtinBytes"`
	LSPBytes     int            `json:"lspBytes"`
	MCPBytes     map[string]int `json:"mcpBytes"`
	TotalBytes   int            `json:"totalBytes"`
	// Tools counts the specs each total is made of.
	BuiltinTools int            `json:"builtinTools"`
	LSPTools     int            `json:"lspTools"`
	MCPTools     map[string]int `json:"mcpTools"`
	// UndiscoveredMCP lists eligible servers whose catalog is not yet available.
	// TotalBytes counts only known Core specs, not transport framing or cache usage.
	UndiscoveredMCP []string `json:"undiscoveredMcp,omitempty"`
}

// ToolSchemaCost measures what a request pays for tool schemas in this workspace: the Core tools a
// host's top-level run under the full policy is offered without a delegation grant (coreTools), the
// language-server tools when a server is attached, and each configured MCP server's exposed tools.
// It reads catalogs only; nothing is started.
func (e *Engine) ToolSchemaCost(ctx context.Context, query CapabilityQuery) (ToolSchemaCost, error) {
	workspace, err := e.lspWorkspace(ctx, query.SessionID)
	if err != nil {
		return ToolSchemaCost{}, err
	}
	cost := ToolSchemaCost{MCPBytes: map[string]int{}, MCPTools: map[string]int{}}
	view, err := e.catalogTools(ctx, workspace, query, false)
	if err != nil {
		return ToolSchemaCost{}, err
	}
	allow, deny := view.grant.Allowlist, view.grant.Denylist
	configs := map[string]mcp.Config{}
	engine, client := view.plan.registry, view.plan.clientMCP
	var reserved map[string]bool
	for _, registry := range []*mcp.Registry{engine, client} {
		if registry == nil {
			continue
		}
		listed := registry.Configs()
		if registry == engine && client != nil {
			reserved = mcp.ReservedServerIDs(listed)
		}
		for _, cfg := range listed {
			if registry == engine || !reserved[cfg.ID] {
				configs[cfg.ID] = cfg
			}
		}
		for _, id := range registry.MissingCatalogs(workspace) {
			if registry == client && reserved[id] {
				continue
			}
			cfg, ok := configs[id]
			if ok && !cfg.HostOnly && !query.deniesProvider(id) && (query.Capability == "" || query.Capability == mcpCapability(cfg)) && mcpServerOfferable(cfg, allow, deny) {
				cost.UndiscoveredMCP = append(cost.UndiscoveredMCP, id)
			}
		}
	}
	slices.Sort(cost.UndiscoveredMCP)
	var builtin, lsp []protocol.ToolSpec
	byServer := map[string][]protocol.ToolSpec{}
	for _, tool := range view.entries {
		if !tool.Included {
			continue
		}
		spec := tool.Spec
		switch {
		case tool.Source == "lsp":
			if !query.deniesProvider("lsp") && (query.Capability == "" || query.Capability == "code.intelligence") {
				lsp = append(lsp, spec)
			}
		case strings.HasPrefix(tool.Source, "mcp:"):
			id := strings.TrimPrefix(tool.Source, "mcp:")
			if !query.deniesProvider(id) && (query.Capability == "" || query.Capability == mcpCapability(configs[id])) {
				byServer[id] = append(byServer[id], spec)
			}
		default:
			if query.Capability == "" || query.Capability == builtinCapability(spec.Name) {
				builtin = append(builtin, spec)
			}
		}
	}
	if len(builtin) > 0 {
		cost.BuiltinTools, cost.BuiltinBytes = len(builtin), specBytes(builtin)
	}
	if len(lsp) > 0 {
		cost.LSPTools, cost.LSPBytes = len(lsp), specBytes(lsp)
	}
	cost.TotalBytes = cost.BuiltinBytes + cost.LSPBytes
	for id, specs := range byServer {
		cost.MCPTools[id], cost.MCPBytes[id] = len(specs), specBytes(specs)
		cost.TotalBytes += cost.MCPBytes[id]
	}
	return cost, nil
}

// specBytes is the JSON size of a tool spec list, the shape a provider request carries.
func specBytes(specs []protocol.ToolSpec) int {
	raw, err := json.Marshal(specs)
	if err != nil {
		return 0
	}
	return len(raw)
}

// discoverMCPCatalogs starts the servers whose tool list is not known yet, so the run about to be
// prepared can offer their tools: a run that may use a server needs its tool list (ADR-0021 §3). It is
// a no-op for every server whose catalog a previous start recorded — the steady state — and a failure
// is recorded as that server's lastError: the server contributes no tools and the run continues. A
// server the host's tool filters keep from the whole run is not started (mcpServerOfferable). The
// wait is bounded in total, and the calls run concurrently so N cold servers cost one handshake, not N.
// Return the pinned plans so a preassembled Host toolset can register only their live tools.
func (e *Engine) discoverMCPCatalogs(ctx context.Context, engine, client *mcp.Registry, workspace string, allowlist, denylist []string) []mcp.Discovery {
	// One discovery deadline, but no shared process, credentials or catalog cache.
	var missing []mcp.Discovery
	var configured map[string]bool
	if engine != nil && client != nil {
		configured = mcp.ReservedServerIDs(engine.Configs())
	}
	for _, registry := range []*mcp.Registry{engine, client} {
		if registry == nil {
			continue
		}
		for _, id := range registry.MissingCatalogs(workspace) {
			if registry == client && configured[id] {
				e.log.Warn("skipping client MCP server: ID reserved by engine configuration")
				continue
			}
			if start, cfg, ok := registry.PlanDiscovery(id); ok && mcpServerOfferable(cfg, allowlist, denylist) {
				missing = append(missing, start)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	discoverCtx, cancel := context.WithTimeout(ctx, mcpCatalogDiscoveryBudget)
	defer cancel()
	done := make(chan struct{}, len(missing))
	for _, server := range missing {
		go func() {
			defer func() { done <- struct{}{} }()
			_ = server.Start(discoverCtx, workspace)
		}()
	}
	for range missing {
		select {
		case <-done:
		case <-discoverCtx.Done():
			return missing
		}
	}
	return missing
}

// mcpServerOfferable reports whether a run with the host's allowlist and denylist could be offered a
// tool of cfg, judged from configuration alone: an allowlist that names no tool under the server's
// prefix, or a denylist that names every tool of its include list, withholds the server for the whole
// run. Anything else counts as offerable — an empty include list leaves the tool names unknown, a
// workflow narrows the allowlist per step and may widen it again on a later step, and the policy
// decision needs the permissions the catalog carries — so the rule only ever skips a start the run
// could not use.
func mcpServerOfferable(cfg mcp.Config, allowlist, denylist []string) bool {
	if allowlist != nil {
		prefix := mcp.AgentToolPrefix(cfg.ID)
		named := false
		for _, name := range allowlist {
			if strings.HasPrefix(strings.TrimSpace(name), prefix) {
				named = true
				break
			}
		}
		if !named {
			return false
		}
	}
	if len(cfg.Include) == 0 || len(denylist) == 0 {
		return true
	}
	denied := make(map[string]bool, len(denylist))
	for _, name := range denylist {
		denied[strings.TrimSpace(name)] = true
	}
	for _, tool := range cfg.Include {
		if !denied[mcp.AgentToolName(cfg.ID, tool)] {
			return true
		}
	}
	return false
}

// mcpCatalogDiscoveryBudget bounds how long a run start waits for the catalogs it does not know yet.
const mcpCatalogDiscoveryBudget = 10 * time.Second

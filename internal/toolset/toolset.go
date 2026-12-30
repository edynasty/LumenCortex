package toolset

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/editing"
	"github.com/edynasty/LumenCortex/internal/lsp"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/shell"
	"github.com/edynasty/LumenCortex/protocol"
)

const (
	PolicyReadOnly  = "read-only"
	PolicyWorkspace = "workspace"
	PolicyFull      = "full"
	maxReadBytes    = 128 << 10
	maxEditBytes    = 4 << 20
	maxListEntries  = 500
)

type Options struct {
	Workspace string
	Policy    string
	Shell     *shell.Runner
	// ApproveExec is a run-local, one-call decision for interactive workspace
	// commands. The host supplies it only on interactive root runs. It sees
	// the effective arguments after lifecycle guards, never an MCP request.
	ApproveExec func(context.Context, string, map[string]any) bool
	// LSP is the workspace's language servers as this run reaches them (lsp.Manager.ForRun): whether a
	// call may start a server is decided there, by the workspace's trust (ADR-0013).
	LSP        *lsp.Access
	MCP        *mcp.Registry
	ClientMCP  *mcp.Registry // approved for this session and turn only
	MCPDirect  bool          // present permitted schemas without a selection step
	CurrentMCP func() *mcp.Registry
	Subagents  SubagentController
	// SubagentAgents are the catalog agents spawn_subagent may run (ADR-0009 A3): delegation use,
	// read-only ceiling. They form the tool's agent enum; empty offers no agent parameter (explore runs).
	SubagentAgents []config.AgentInfo
	// Threads backs read_thread and recall (ADR-0010 D3); nil offers neither.
	Threads ThreadReader
	// NoRecall omits only cross-thread search when admission found no readable history.
	NoRecall bool
	// SingleReadFile keeps each path visible to hosts with per-call argument guards.
	SingleReadFile bool
	// Knowledge backs read_knowledge (R1b/T5a); nil (cognition not enabled) does not offer it.
	Knowledge KnowledgeReader
	Cognitive CognitiveAccess
	// Skills backs read_skill; nil (a run whose catalog offers no skill) does not offer it.
	Skills SkillReader
	// Notebook backs notebook_list/read/update (ADR-0020); nil offers none of them.
	Notebook NotebookStore
	// NoWorkUnits omits the loop's work-unit tools, not the rest of Task State.
	NoWorkUnits bool
	// NoBashPipeProbe leaves foreground commands untouched, without an EXIT trap.
	NoBashPipeProbe bool
	// Protected is the state the file tools refuse to reach (ADR-0016). The zero value protects nothing.
	Protected Protected
	// Standalone runners may override the foreground limits at subsecond
	// precision. Managed runtimes supply the execution settings on Shell.
	ShellTimeout    time.Duration
	ShellMaxTimeout time.Duration
	// JobOutputBytes retains bounded output across promotion; zero selects the global default.
	JobOutputBytes int
	// Jobs is the background job queue of the run's session (ADR-0019 §3); nil offers no job tools and
	// no background mode.
	Jobs JobController
	// Outputs keeps the command output bash results cut and backs read_output (ADR-0019 §1); nil keeps
	// none and offers no such tool.
	Outputs OutputStore
	// Wakeups backs wakeup_schedule and wakeup_cancel (ADR-0019 §4); nil offers neither.
	Wakeups WakeupController
	// Logger receives the tools' own log lines; nil discards them. LSP lifecycle lines come from the
	// manager, which has its own logger.
	Logger *slog.Logger
	// SessionID is the session the run belongs to. A server configured with a session binding receives
	// it instead of a model-supplied id (a computer session is bound to the run that opened it).
	SessionID string
	// Editing is the editing engine the file tools commit through. The runtime passes one per Engine so
	// every run of a session shares its snapshots and the collaboration layer shares its leases; nil
	// builds a private one over the toolset's workspace.
	Editing *editing.Engine
	// Events publishes a runtime event; nil discards it. The runtime binds it to the event bus, so an
	// edit.committed or edit.conflict reaches Desktop and the session's durable history.
	Events func(kind, sessionID string, payload map[string]any)
}
type Set struct {
	workspace       string
	realWorkspace   string
	policy          string
	approveExec     func(context.Context, string, map[string]any) bool
	shell           *shell.Runner
	repository      *repository.Service
	lsp             *lsp.Access
	mcp             *mcp.Registry
	clientMCP       *mcp.Registry
	mcpDirect       bool
	currentMCP      func() *mcp.Registry
	subagents       SubagentController
	subagentAgents  []config.AgentInfo
	threads         ThreadReader
	knowledge       KnowledgeReader
	cognitive       CognitiveAccess
	skills          SkillReader
	notebooks       NotebookStore
	extensions      *extensionGateway
	noWorkUnits     bool
	noBashPipeProbe bool
	protected       Protected
	foregroundWait  time.Duration
	jobOutputBytes  int
	// shellTimeoutDefault is Options.ShellTimeout with its default applied.
	shellTimeoutDefault time.Duration
	// shellMaxTimeout is Options.ShellMaxTimeout with its default applied.
	shellMaxTimeout time.Duration
	jobs            JobController
	leases          jobLeases
	outputs         OutputStore
	wakeups         WakeupController
	log             *slog.Logger
	// sessionID is Options.SessionID.
	sessionID string
	// edit is the editing engine every write commits through.
	edit *editing.Engine
	// events publishes edit events; nil discards them.
	events func(kind, sessionID string, payload map[string]any)
	tools  map[string]tool
}
type tool struct {
	spec       protocol.ToolSpec
	execute    func(context.Context, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error)
	mcpBinding *mcp.AgentTool // immutable owner, configuration and raw names, not just the alias
}

type patch struct {
	Path      string `json:"path"`
	Operation string `json:"operation"`
	Edits     []edit `json:"edits"`
	Content   string `json:"content"`
}
type edit struct {
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
}
type plan struct{ operation, file, relative, original, next string }

func New(opts Options) (*Set, error) {
	if opts.Workspace == "" {
		return nil, errors.New("workspace is required")
	}
	root, err := filepath.Abs(opts.Workspace)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	policy := opts.Policy
	if policy == "" {
		policy = PolicyReadOnly
	}
	if policy != PolicyReadOnly && policy != PolicyWorkspace && policy != PolicyFull {
		return nil, fmt.Errorf("unknown policy: %s", policy)
	}
	runner := opts.Shell
	if runner == nil {
		runner = shell.New(root)
	}
	// The bash tool runs in bash (ADR-0019 §0); a runner the host shares with checks and RunShell keeps
	// its own interpreter for those, so the tool gets a copy. An injected interpreter is kept.
	bash := *runner
	if bash.Interpreter.IsZero() {
		bash.Interpreter = shell.Bash()
	}
	runner = &bash
	repoService, err := repository.New(root)
	if err != nil {
		return nil, err
	}
	if !opts.Protected.empty() {
		trees := opts.Protected.Trees
		if opts.Protected.PrivateRoot != "" && within(real, opts.Protected.PrivateRoot) {
			trees = append(trees[:len(trees):len(trees)], opts.Protected.PrivateRoot)
		}
		repoService = repoService.WithWorkspaceExcludes(trees, opts.Protected.Legacy, matchesLegacy)
	}
	shellTimeout, shellMaxTimeout := ShellTimeouts(runner.Execution, opts.Jobs != nil)
	if opts.ShellMaxTimeout > 0 {
		shellMaxTimeout = opts.ShellMaxTimeout
	}
	if opts.ShellTimeout > 0 {
		shellTimeout = opts.ShellTimeout
	}
	if opts.Jobs == nil || opts.ShellMaxTimeout > 0 || opts.ShellTimeout > 0 {
		shellTimeout = min(shellTimeout, shellMaxTimeout)
	}
	s := &Set{workspace: root, realWorkspace: real, policy: policy, shell: runner, repository: repoService, lsp: opts.LSP, mcp: opts.MCP, currentMCP: opts.CurrentMCP, subagents: opts.Subagents, subagentAgents: opts.SubagentAgents, threads: opts.Threads, knowledge: opts.Knowledge, skills: opts.Skills, notebooks: opts.Notebook, protected: opts.Protected, shellTimeoutDefault: shellTimeout, shellMaxTimeout: shellMaxTimeout, jobs: opts.Jobs, outputs: opts.Outputs, wakeups: opts.Wakeups, log: newToolsetLogger(opts.Logger), sessionID: opts.SessionID, events: opts.Events, tools: map[string]tool{}}
	if policy == PolicyWorkspace {
		s.approveExec = opts.ApproveExec
	}
	s.clientMCP = opts.ClientMCP
	s.mcpDirect = opts.MCPDirect
	s.noWorkUnits = opts.NoWorkUnits
	s.noBashPipeProbe = opts.NoBashPipeProbe
	s.leases, _ = opts.Jobs.(jobLeases)
	if opts.Jobs != nil {
		s.foregroundWait = time.Duration(runner.Execution.SoftTimeoutSeconds) * time.Second
		if s.foregroundWait <= 0 {
			s.foregroundWait = config.DefaultSoftTimeoutSeconds * time.Second
		}
	}
	s.jobOutputBytes = opts.JobOutputBytes
	if s.jobOutputBytes <= 0 {
		s.jobOutputBytes = config.DefaultJobOutputBytes
	}
	// Every write goes through one editing engine. The runtime passes a shared one (so a session's
	// snapshots and the collaboration layer's leases outlive a run); a toolset built on its own gets a
	// private one, which keeps the same commit path in tests and in the capability catalog.
	if opts.Editing != nil {
		s.edit = opts.Editing
	} else {
		engine, err := editing.New(editing.Options{Root: root, Host: s})
		if err != nil {
			return nil, err
		}
		s.edit = engine
	}
	s.cognitive = opts.Cognitive
	s.registerCognitiveTools()
	s.registerBuiltins(opts.NoRecall, opts.SingleReadFile)
	return s, nil
}

// MCPDirect controls presentation only, not registration or execution policy.
func (s *Set) MCPDirect() bool { return s.mcpDirect }

// WorkUnitToolsEnabled reports the admission decision for the loop-owned tools.
func (s *Set) WorkUnitToolsEnabled() bool { return !s.noWorkUnits }

func (s *Set) Specs(allow []string) []protocol.ToolSpec {
	allowed := map[string]bool{}
	if allow != nil {
		for _, n := range allow {
			allowed[n] = true
		}
	}
	liveMCP := s.liveMCPBindings()
	names := make([]string, 0, len(s.tools))
	effective := make(map[string]protocol.ToolSpec, len(s.tools))
	for name, t := range s.tools {
		if allow != nil && !allowed[name] {
			continue
		}
		spec := t.spec
		if t.mcpBinding != nil {
			live := liveMCP[name]
			if !sameMCPBinding(t.mcpBinding, live) {
				continue
			}
			spec.Permission = mcpEffectiveToolPermission(live)
		}
		if !s.policyAllows(spec) && !s.RequiresExecApproval(name) {
			continue
		}
		effective[name] = spec
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]protocol.ToolSpec, 0, len(names))
	for _, n := range names {
		out = append(out, effective[n])
	}
	return out
}

// CatalogTool is one registered tool with its origin: "builtin", "lsp", or "mcp:<serverID>".
type CatalogTool struct {
	Spec   protocol.ToolSpec
	Source string
}

// Catalog returns every registered tool with its origin, sorted by name, before the policy and
// allowlist filters: the whole universe a step's tool list is drawn from. A prompt report uses it to
// name the tools a policy or an allowlist withholds, so the report explains the run rather than only
// listing what survived the filters.
func (s *Set) Catalog() []CatalogTool {
	liveMCP := s.liveMCPBindings()
	names := make([]string, 0, len(s.tools))
	for name, t := range s.tools {
		if t.mcpBinding != nil && !sameMCPBinding(t.mcpBinding, liveMCP[name]) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]CatalogTool, 0, len(names))
	for _, name := range names {
		source := "builtin"
		switch binding := s.tools[name].mcpBinding; {
		case binding != nil:
			source = "mcp:" + binding.ServerID
		case strings.HasPrefix(name, "lsp_"):
			source = "lsp"
		}
		out = append(out, CatalogTool{Spec: s.tools[name].spec, Source: source})
	}
	return out
}

// RequiresExecApproval identifies the command surface offered only for an
// interactive decision. It is not a standing grant for nested callbacks.
func (s *Set) RequiresExecApproval(name string) bool {
	if s.approveExec == nil {
		return false
	}
	switch name {
	case protocol.ToolBash, ToolReadOutput, "job_status", "job_output", "job_wait", "job_cancel", "job_extend", "job_list":
		return true
	}
	return false
}

type withoutExecApprovalKey struct{}

// WithoutExecApproval prevents a nested dispatch from using the interactive
// command channel, even when the caller wraps the set behind a narrower API.
func WithoutExecApproval(ctx context.Context) context.Context {
	return context.WithValue(ctx, withoutExecApprovalKey{}, true)
}

func (s *Set) Execute(ctx context.Context, name string, args map[string]any, onOutput func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	t, ok := s.tools[name]
	if !ok {
		return protocol.ToolResult{}, fmt.Errorf("unknown tool: %s", name)
	}
	// MCP tools enforce policy against the live registry permission inside their execution
	// boundary (CallAgentTool -> AllowTool) so a tool narrowed after registration is not
	// erroneously rejected by a frozen registration-time spec while still failing closed.
	if t.mcpBinding == nil && !s.policyAllows(t.spec) {
		if !s.RequiresExecApproval(name) || ctx.Value(withoutExecApprovalKey{}) != nil {
			return protocol.ToolResult{Denied: true, Permission: t.spec.Permission, Content: `{"error":"tool denied by policy"}`}, nil
		}
		if err := ctx.Err(); err != nil {
			return protocol.ToolResult{}, err
		}
		// The approver can decide, not rewrite the arguments that passed the
		// guards. job_ids is the command surface's only non-scalar argument.
		view := maps.Clone(args)
		if ids, ok := args["job_ids"].([]any); ok {
			view["job_ids"] = slices.Clone(ids)
		}
		approved := s.approveExec(ctx, name, view)
		if err := ctx.Err(); err != nil {
			return protocol.ToolResult{}, err
		}
		if !approved {
			return protocol.ToolResult{Denied: true, Permission: t.spec.Permission, Content: `{"error":"execution denied by user"}`}, nil
		}
	}
	return t.execute(ctx, args, onOutput)
}
func (s *Set) policyAllows(spec protocol.ToolSpec) bool {
	// A state tool writes only the run's own durable working memory (its notebook), never a workspace
	// file or a command, so every policy admits it - the read-only one included (ADR-0020).
	if spec.Permission == PermissionState {
		return true
	}
	if s.policy == PolicyFull {
		return true
	}
	if s.policy == PolicyReadOnly {
		return spec.Permission == "read"
	}
	// These tools exist only after the host opts into BindEval. They execute in
	// private sandboxed kernels; callbacks and artifact exports retain this set's
	// workspace policy. This grants no shell, job or MCP exec authority.
	switch spec.Name {
	case "eval", "eval_create", "eval_control", "eval_artifact":
		return true
	}
	return spec.Permission == "read" || spec.Permission == "write"
}
func (s *Set) add(spec protocol.ToolSpec, fn func(context.Context, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error)) {
	s.tools[spec.Name] = tool{spec: spec, execute: fn}
}

func (s *Set) addMCP(binding mcp.AgentTool, spec protocol.ToolSpec, fn func(context.Context, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error)) {
	s.tools[spec.Name] = tool{spec: spec, execute: fn, mcpBinding: &binding}
}

// builtinSpecs is the static tool list every run has, before the policy and allowlist filters. It is
// the one definition of those specs: registerBuiltins binds each to its handler, and the capability
// registry reads them from a toolset built as a run builds it. bash's description names the interpreter
// it really runs (ADR-0019 §0) and offers mode "background" only where a job queue exists (ADR-0019 §3).
// git_status and git_diff were removed (ADR-0019 §0): the agent runs git through bash; the host's Git
// API (repository.Service) is unchanged.
func builtinSpecs(interp shell.Interpreter, handoff time.Duration, batchRead bool) []protocol.ToolSpec {
	read := "Read workspace text (ranges or anchors=true include edit revisions) or PNG/JPEG/GIF/WebP up to 10 MiB (metadata, pixels if supported). Other NUL data rejected."
	if batchRead {
		read += " Or pass files alone: 1-8 path/range objects, ordered results with per-item errors."
	}
	return []protocol.ToolSpec{
		{Name: "search_text", Description: "Find literal text or set regex=true for Go RE2 (foo|bar); start with a small limit and narrow path or glob. One match per line with 1-based line and byte column. Glob supports **/*.{ts,tsx}; context adds before/after lines.", Permission: "read", Parameters: obj(map[string]any{
			"query": str(), "path": str(), "glob": str(), "regex": map[string]any{"type": "boolean"}, "ignore_case": map[string]any{"type": "boolean"},
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": repository.MaxSearchResults}, "context": map[string]any{"type": "integer", "minimum": 0, "maximum": repository.MaxSearchContext},
		}, "query")},
		{Name: "find_files", Description: "Find files by basename or path glob; start with a narrow pattern and small limit. In src/**/*.go or **/*.{ts,tsx}, ** spans zero or more directories. Does not search contents.", Permission: "read", Parameters: obj(map[string]any{"pattern": str(), "path": str(), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": repository.MaxSearchResults}}, "pattern")},
		{Name: "read_file", Description: read, Permission: "read", Parameters: readFileParameters(batchRead)},
		{Name: "list_dir", Description: "List one workspace directory; start with limit=20 for orientation. Entries are sorted by name; truncated indicates omissions.", Permission: "read", Parameters: obj(map[string]any{
			"path": str(), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": maxListEntries},
		}, "path")},
		{Name: "write_file", Description: "Create or replace a UTF-8 file. Refused when the file changed since this session read it; pass base_rev to name the revision.", Permission: "write", MutatesWorkspace: true, Parameters: obj(map[string]any{"path": str(), "content": str(), "base_rev": str()}, "path", "content")},
		{Name: "replace_in_file", Description: "Replace one unique exact fragment; use base_rev to require a particular read. Reread after conflicts.", Permission: "write", MutatesWorkspace: true, Parameters: obj(map[string]any{"path": str(), "old_text": str(), "new_text": str(), "base_rev": str()}, "path", "old_text", "new_text")},
		{Name: "apply_patch", Description: "Apply a validated batch of exact text edits, creates or deletes inside the workspace. All paths are checked before writing; a later failure keeps the already published prefix and reports every path's state.", Permission: "write", MutatesWorkspace: true, Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{"patches": map[string]any{
				"type": "array", "minItems": 1,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path":      str(),
						"operation": map[string]any{"type": "string", "enum": []string{"update", "create", "delete"}},
						"edits":     map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"old_text": str(), "new_text": str()}, "required": []string{"old_text", "new_text"}, "additionalProperties": false}},
						"content":   str(),
					},
					"required": []string{"path", "operation"}, "additionalProperties": false,
				},
			}},
			"required": []string{"patches"}, "additionalProperties": false,
		}},
		bashSpec(interp, handoff),
	}
}

// bashSpec is the command tool's spec for a run whose commands run in interp, with the background mode
// when the run has a job queue.
func bashSpec(interp shell.Interpreter, handoff time.Duration) protocol.ToolSpec {
	bashParams := map[string]any{
		"command":     str(),
		"timeout_sec": map[string]any{"type": "integer", "minimum": 1, "maximum": maxShellTimeoutSeconds, "description": "Hard limit from process start, including background time. Cannot be extended; configured caps and run deadlines still apply."},
	}
	description := bashDescription(interp)
	if handoff > 0 {
		bashParams["mode"] = map[string]any{"type": "string", "enum": []string{"foreground", "background"}}
		bashParams["yield_sec"] = map[string]any{"type": "integer", "minimum": 1, "maximum": maxShellYieldSeconds,
			"description": "Foreground wait before handoff, bounded by the lease and hard limits. The same process continues; do not restart it."}
		description += fmt.Sprintf(` Foreground commands still running after %ds normally return a job ID and partial output. mode "background" submits immediately. Do independent work, then job_wait by ID if offered. Active jobs block task completion. Job output keeps head and tail only.`, int(handoff/time.Second))
	}
	return protocol.ToolSpec{Name: protocol.ToolBash, Description: description, Permission: "exec", MutatesWorkspace: true, Parameters: obj(bashParams, "command")}
}

// registerBuiltins binds the static specs to their handlers.
func (s *Set) registerBuiltins(noRecall, singleRead bool) {
	handlers := map[string]func(context.Context, map[string]any, func(protocol.ToolOutput)) (protocol.ToolResult, error){
		"search_text":     s.searchText,
		"find_files":      s.findFiles,
		"read_file":       s.readFile,
		"list_dir":        s.listDir,
		"write_file":      s.writeFile,
		"replace_in_file": s.replaceFile,
		"apply_patch":     s.applyPatch,
		protocol.ToolBash: s.runShell,
	}
	if singleRead {
		// Execute is also called directly, without a provider schema validator.
		handlers["read_file"] = func(ctx context.Context, args map[string]any, out func(protocol.ToolOutput)) (protocol.ToolResult, error) {
			if _, batch := args["files"]; batch {
				return protocol.ToolResult{}, errors.New("read_file requires one path per call under host hooks")
			}
			return s.readFile(ctx, args, out)
		}
	}
	for _, spec := range builtinSpecs(s.shell.Interpreter, s.foregroundWait, !singleRead) {
		s.add(spec, handlers[spec.Name])
	}
	s.registerLSPTools()
	if s.mcp != nil || s.clientMCP != nil {
		s.registerMCPTools(nil)
	}
	if s.subagents != nil {
		s.registerSubagentTools()
	}
	if s.jobs != nil {
		s.registerJobTools()
	}
	if s.outputs != nil {
		s.registerOutputTool()
	}
	s.registerThreadTools(noRecall)
	s.registerKnowledgeTool()
	s.registerSkillTools()
	s.registerWakeupTools()
	s.registerNotebookTools()
	s.registerEditingTools()
}

func str() map[string]any { return map[string]any{"type": "string"} }

// obj builds an object schema. JSON Schema requires "required" to be an array of strings when present,
// so a schema without required properties omits the member rather than emitting null.
func obj(props map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

package runtime

import (
	"cmp"
	"context"
	"slices"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/mcp"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// toolPlan binds one run's providers. The empty run ID denotes a non-executing
// preview. A real run supplies the admitted posture; a child reservation supplies
// its explicit ceiling. Only a preview without either may consult activation.
type toolPlan struct {
	life                                          context.Context // retained controllers only; preparation uses the caller's context
	cfg                                           *config.Config
	workspace, sessionID, parentID, runID, policy string
	trusted, maintenance, eval, tasks             bool
	workUnits                                     bool // a host workflow or existing unit state requires the tools
	approveExec                                   func(context.Context, string, map[string]any) bool
	cognition                                     *bool
	allow, deny                                   []string
	subagents                                     toolset.SubagentController
	spawnAgents                                   []config.AgentInfo
	skills                                        toolset.SkillReader
	registry, clientMCP                           *mcp.Registry
	checks                                        runChecks
}

// toolDenylist is shared by admission, reservations and the read-only reports.
func (e *Engine) toolDenylist(ctx context.Context, names, global []string) ([]string, error) {
	if e.botHome != nil {
		// There is no project policy in a Home; global denials still narrow its grant.
		return protocol.CanonicalToolNames(global), nil
	}
	policy, err := e.ToolPolicy(ctx)
	if err != nil {
		return nil, err
	}
	if policy.LegacyChanged {
		return nil, ErrToolPolicySourceChanged
	}
	names = protocol.CanonicalToolNames(names)
	if len(global) == 0 && len(policy.DisabledToolIDs) == 0 {
		return names, nil
	}
	denied := make([]string, 0, len(names)+len(global)+len(policy.DisabledToolIDs))
	denied = append(denied, names...)
	denied = append(denied, global...)
	denied = append(denied, policy.DisabledToolIDs...)
	slices.Sort(denied)
	return slices.Compact(denied), nil
}

// boundChildTools preserves the reservation's order and never turns an empty
// intersection into a nil (unrestricted) allowlist.
func boundChildTools(allow, reserved []string) []string {
	if allow == nil && reserved != nil {
		return reserved
	}
	out := make([]string, 0, min(len(allow), len(reserved)))
	for _, name := range reserved {
		if slices.Contains(allow, name) {
			out = append(out, name)
		}
	}
	return out
}

// previewTools keeps the registry and turn binding used by the report with
// the plan. Capability and cost reports must not switch to the engine alone.
func (e *Engine) previewTools(ctx context.Context, p *toolPlan) (*toolset.Set, error) {
	on, err := e.store.PreviewCognition(ctx, p.sessionID)
	if err != nil {
		return nil, err
	}
	p.cognition = &on
	if p.sessionID != "" {
		purpose, err := e.store.SessionPurpose(ctx, p.sessionID)
		if err != nil {
			return nil, err
		}
		p.maintenance = purpose == session.PurposeMaintenance
	}
	if p.parentID == "" && !p.maintenance {
		p.registry = e.mcpRegistry
		if p.sessionID != "" {
			p.clientMCP = mcp.ClientRegistry(ctx, e.workspace, p.sessionID)
		}
	}
	return e.assembleTools(ctx, *p)
}

// assembleTools is the sole registration path for runs, reports and child
// contracts. Registration samples topology once. It never grants read access:
// the actual controllers still check ownership, policy and fences on every pull.
func (e *Engine) assembleTools(ctx context.Context, p toolPlan) (*toolset.Set, error) {
	if e.botHome != nil {
		// Do not bind controllers, client MCP, extensions, file history or job queues.
		// The private run binding adds only its admitted Sentinel operations.
		return toolset.New(toolset.Options{
			Workspace: e.workspace, SessionID: p.sessionID, Policy: toolset.PolicyReadOnly,
			Skills: p.skills, NoRecall: true, NoWorkUnits: true, NoBashPipeProbe: true,
		})
	}
	child, preview := p.parentID != "", p.runID == ""
	if preview {
		p.runID = "report"
	}
	if child || p.maintenance {
		p.registry, p.clientMCP, p.subagents = nil, nil, nil
	}
	history, err := e.store.HasRecallSource(ctx, p.sessionID)
	if err != nil {
		return nil, err
	}
	threads := threadReader{engine: e, sessionID: p.sessionID, workspace: p.workspace}
	eff := p.cfg.Effective()
	runner := *e.shell
	runner.Workspace, runner.Execution = p.workspace, eff.Execution
	opts := toolset.Options{
		Workspace: p.workspace, Policy: p.policy, SessionID: p.sessionID,
		ApproveExec:     p.approveExec,
		Shell:           &runner,
		JobOutputBytes:  eff.Execution.JobOutputBytes,
		NoBashPipeProbe: !config.Enabled(eff.Features.BashPipeProbe, true),
		NoWorkUnits:     !p.workUnits && !config.Enabled(eff.Features.WorkUnits, true),
		Jobs:            e.runJobs(p.sessionID, p.runID, p.workspace), Outputs: e.runOutputs(p.sessionID),
		MCP: p.registry, ClientMCP: p.clientMCP, MCPDirect: config.Enabled(eff.Features.MCPDirect, false),
		Subagents: p.subagents, SubagentAgents: p.spawnAgents,
		Threads: threads, NoRecall: !history, Skills: p.skills,
		SingleReadFile: agent.HasToolGuards(e.hookRegistryForRun()),
		Protected:      e.protected, Editing: e.editing,
		Logger: e.log.With("session_id", p.sessionID, "run_id", p.runID),
	}
	if config.Enabled(eff.Features.LSP, true) {
		opts.LSP = e.lspForRun(p.workspace, p.trusted, eff.LSP, eff.Execution)
	}
	if eff.Features.Notebooks == "on" {
		opts.Notebook = newNotebookAccess(e, p.sessionID, p.runID)
	}
	if !preview {
		opts.Events = func(kind, sid string, payload map[string]any) { e.events.publish(kind, sid, payload) }
	}
	if p.registry != nil {
		opts.CurrentMCP = func() *mcp.Registry { return e.mcpRegistry }
	}
	if p.cognition != nil && *p.cognition && !p.maintenance {
		reader := &knowledgeReader{runChecks: p.checks, runID: p.runID, workspace: p.workspace}
		if !preview && !child {
			reader.remaining = revalidationBudget
		}
		opts.Knowledge = reader
		opts.Cognitive = cognitiveAccess{engine: e, sessionID: p.sessionID, runID: p.runID}
	}
	// A timer alone cannot start an agent. A standalone CLI has no supervisor.
	if !child && !p.maintenance && e.schedules != nil && e.agentRunnerRef() != nil {
		if preview {
			opts.Wakeups = wakeups{engine: e, sessionID: p.sessionID, policy: p.policy}
		} else {
			opts.Wakeups = e.wakeupsFor(p.sessionID, p.policy, p.allow, p.deny)
		}
	}
	set, err := toolset.New(opts)
	if err != nil {
		return nil, err
	}
	if !p.maintenance {
		set.BindUsageStatus(e.usageStatus(p.sessionID, eff.Concurrency.MaxChildrenPerParent))
	}
	life := cmp.Or(p.life, ctx)
	// A direct RunAgent may still own an earlier child's notifications. A
	// supervised root needs the pull surface before its first spawn, not after.
	hub := child || p.subagents != nil || p.tasks
	if !hub && !p.maintenance && p.sessionID != "" {
		n, err := e.store.CountChildren(ctx, p.sessionID, "")
		if err != nil {
			return nil, err
		}
		hub = n > 0
	}
	if hub && !p.maintenance {
		if !child {
			set.BindTaskInspector(threads.inspectTask)
		}
		if err := set.BindWorkerMessages(runMessenger{engine: e, life: life, root: cmp.Or(p.parentID, p.sessionID), sender: p.sessionID}); err != nil {
			return nil, err
		}
	}
	if p.eval {
		if preview {
			if e.evalOptions == nil {
				return nil, ErrEvalDisabled
			}
		} else if _, err := e.evalHost(ctx); err != nil {
			return nil, err
		}
		if err := set.BindEval(runEval{engine: e, sessionID: p.sessionID, parentID: p.parentID, runID: p.runID, files: set}); err != nil {
			return nil, err
		}
	}
	if err := e.bindExtensions(life, p, &eff, set, preview); err != nil {
		return nil, err
	}
	return set, nil
}

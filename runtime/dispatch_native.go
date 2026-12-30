package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/dispatch"
	"github.com/edynasty/LumenCortex/internal/repository"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/internal/toolset"
	"github.com/edynasty/LumenCortex/protocol"
)

// Assessment is a configuration observation, not a connection test. It must
// also be safe while BeginRun holds a target write transaction: no database
// reads, provider construction, Git operations or project discovery here.
func (e *Engine) DispatchAssessment(ctx context.Context, spec dispatch.Spec) (dispatch.Assessment, error) {
	assessment, _, err := e.dispatchPlan(ctx, spec)
	return assessment, err
}

type nativeDispatch struct {
	plan   *modelPlan
	budget config.Budget
	allow  []string
}

func (e *Engine) dispatchPlan(ctx context.Context, spec dispatch.Spec) (dispatch.Assessment, *nativeDispatch, error) {
	a := dispatch.Assessment{Harness: spec.Harness}
	if err := ctx.Err(); err != nil {
		return a, nil, err
	}
	if e.botHome != nil || e.worktreeRoot == "" || e.state.DBIncarnation == "" {
		return a, nil, ErrHostIntentUnsupported
	}
	_, _, trusted, err := config.ReadCheckSettings(e.workspace)
	if err != nil || !trusted {
		return a, nil, ErrUntrustedWorkspace
	}
	if spec.Harness == dispatch.OMP {
		a, err := e.assessOMPDispatch(ctx, spec)
		return a, nil, err
	}
	if spec.Harness != dispatch.Native {
		return a, nil, ErrHostIntentUnsupported
	}
	a.Registered = true
	if spec.Model != "" || spec.Mode != "" || spec.Limits.ExternalFallback {
		return a, nil, dispatch.ErrContract
	}
	// Only the global provider route may leave this checkout. A trusted
	// repository is not a grant to redirect credentials, inject a preamble,
	// run an auto-effort judge, or activate an auxiliary model.
	cfg, err := config.LoadBot()
	if err != nil {
		return a, nil, ErrHostIntentUnsupported
	}
	effective := cfg.Effective()
	policy := toolset.PolicyReadOnly
	if len(spec.Paths) > 0 && spec.Limits.Tools > 0 && spec.Limits.Files > 0 {
		policy = toolset.PolicyWorkspace
	}
	plan, err := resolveModelPlan(cfg, startRequest{defaultAgent: config.AgentDefault, grant: agent.AgentGrant{Policy: policy}})
	if err != nil {
		return a, nil, ErrUnknownModel
	}
	// A single route, no failover or recovery after an ambiguous send.
	plan.failover, plan.candidates = nil, plan.candidates[:1]
	plan.models = map[config.ModelRef]agent.Model{plan.session: plan.models[plan.session]}
	if effort := plan.effortFor[plan.session]; effort != "" {
		plan.effort = effort
	}
	denied, err := e.toolDenylist(ctx, nil, effective.DisabledTools)
	if err != nil {
		return a, nil, ErrToolPolicySourceChanged
	}
	// Non-nil empty is an explicit prohibition, not an unrestricted catalog.
	allow := []string{}
	if spec.Limits.Tools > 0 {
		allow = append(allow, "list_dir", "read_file")
		if plan.grant.Policy == toolset.PolicyWorkspace {
			allow = append(allow, "write_file", "replace_in_file", "edit_lines")
		}
		allow = slices.DeleteFunc(allow, func(name string) bool { return slices.Contains(denied, name) })
	}
	budget := runBudget(plan.resolved.Profile, effective.Execution.Budget, nil)
	route, err := plan.childRouteDigest(childRouteVersion)
	if err != nil {
		return a, nil, err
	}
	pin, err := json.Marshal(struct {
		Route, Source, Policy string
		Budget                config.Budget
		Tools                 []string
		Profile               *config.ModelProfile
	}{route, effective.ActiveSource, plan.grant.Policy, budget, allow, plan.resolved.Profile})
	if err != nil {
		return a, nil, err
	}
	a.ConfigDigest, a.Model, a.Mode = config.Digest(pin), string(plan.session), plan.grant.Policy
	a.Confirmed, a.Admissible, a.Steer = true, true, true
	return a, &nativeDispatch{plan: plan, budget: budget, allow: allow}, nil
}

// Reads are promoted to durable execution admissions by RecordExperienceActions.
// This store adds the same live Home fence to those and to all file writes.
// It deliberately has no Sentinel, Goal or manual-Turn credentials.
type dispatchAgentStore struct {
	agentStore
}

func (s dispatchAgentStore) AdmitExecution(ctx context.Context, a session.ExecutionAdmission) error {
	return s.requestGuard(ctx, func() error { return s.agentStore.AdmitExecution(ctx, a) })
}

type dispatchTools struct {
	set          *toolset.Set
	root         string
	allow, paths []string
}

func (d dispatchTools) Specs(allow []string) []protocol.ToolSpec {
	return d.set.Specs(boundChildTools(allow, d.allow))
}

func (d dispatchTools) WorkUnitToolsEnabled() bool { return false }

func (d dispatchTools) Execute(ctx context.Context, name string, args map[string]any, output func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	allowed := slices.Contains(d.allow, name)
	switch name {
	case "read_file", "list_dir":
	case "write_file", "replace_in_file", "edit_lines":
		path, _ := args["path"].(string)
		allowed = allowed && d.permitsWrite(path)
	default:
		allowed = false
	}
	if !allowed {
		return protocol.ToolResult{Denied: true, Content: `{"error":"outside approved scope"}`}, nil
	}
	return d.set.Execute(ctx, name, args, output)
}

// A lexical prefix alone can point into another approved checkout directory
// through a link. Reject every symlink component before the editing engine's
// own identity/containment checks. The final meter independently checks scope.
func (d dispatchTools) permitsWrite(path string) bool {
	if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, `\:`) || !slices.ContainsFunc(d.paths, func(root string) bool {
		return root == "." || root == path || strings.HasPrefix(path, root+"/")
	}) {
		return false
	}
	current := d.root
	for part := range strings.SplitSeq(path, "/") {
		current = filepath.Join(current, part)
		entry, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
		if err != nil || entry.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// Build only capabilities the dispatch owns, never the ambient project's
// interactive tool graph. The actual native loop, terminal transaction, usage
// admissions and run outcome recorder are shared with ordinary native runs.
func (e *Engine) prepareNativeDispatch(ctx context.Context, d *nativeDispatch, job dispatch.Job, hooks dispatch.Hooks, root string, start *session.RunStart) (*preparedRun, error) {
	plan := d.plan
	protected := e.protected
	protected.WP8 = true
	id := start.Dispatch.Target.SessionID
	set, err := toolset.New(toolset.Options{Workspace: root, SessionID: id, Policy: plan.grant.Policy, Protected: protected,
		NoBashPipeProbe: true, NoRecall: true, NoWorkUnits: true, SingleReadFile: true})
	if err != nil {
		return nil, err
	}
	snapshots, err := repository.New(root)
	if err != nil {
		return nil, err
	}
	if err := hooks.Guard(ctx, func() error { return plan.bindClients(e.providerFactory) }); err != nil {
		return nil, err
	}
	ref, retries := string(plan.session), 0
	start.RetryLimit = &retries
	start.Provider, start.Model, start.ModelRef, start.AgentID = &plan.resolved.ProviderID, &plan.resolved.ModelID, &ref, &plan.agentID
	limits := job.Order.Limits
	budget := intersectProposalBudget(d.budget, config.Budget{MaxModelRequests: int(limits.Requests), MaxToolCalls: int(limits.Tools)})
	authority := policyAuthority(plan.grant.Policy)
	if plan.grant.Policy == toolset.PolicyWorkspace {
		authority += " Allowed relative change roots: " + strings.Join(job.Order.Paths, ", ") + "."
	}
	opts := agent.Options{RunID: start.RunID, Session: plan.session, EffortDefault: plan.effort, Budget: budget,
		Deadline: time.UnixMilli(job.DeadlineMS), Decisions: []agent.Decision{plan.agentDecision, plan.decision},
		ToolAllowlist: d.allow, SystemPrompt: agent.SystemPrompt(false, authority), RecordExperienceActions: true}
	if p := plan.resolved.Profile; p != nil {
		opts.MaxSteps, opts.MaxToolCallsPerStep = p.MaxSteps, p.MaxToolCallsPerStep
	}
	return &preparedRun{engine: e, sessionID: id, runID: start.RunID, admission: *start.Admission, loopOpts: opts,
		loop: agent.Loop{Models: plan.models, Snapshots: snapshots, Tools: dispatchTools{set: set, root: root, allow: d.allow, paths: job.Order.Paths},
			Emit: func(event agent.Event) { e.events.publish(event.Type, event.SessionID, event.Data) },
		}}, nil
}

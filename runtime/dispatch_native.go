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

// DispatchProfile resolves posture only. Model/credential selection always
// remains the signed native route, never a project agent's model override.
func (e *Engine) DispatchProfile(id string) (config.AgentInfo, error) {
	if id == "" || id == "default" {
		return config.AgentInfo{}, nil
	}
	cfg, err := e.runConfig("")
	if err != nil {
		return config.AgentInfo{}, err
	}
	eff := cfg.Effective()
	a, ok := eff.Agent(id)
	if !eff.Trusted || !ok || !a.ForDelegation() || a.Digest == "" {
		return config.AgentInfo{}, dispatch.ErrContract
	}
	return a, nil
}
func dispatchCognitionTools(mode string, enabled bool) []string {
	if !enabled {
		return nil
	}
	switch mode {
	case "read_only":
		return []string{"recall_experiences", "assess_cognition"}
	case "read_propose":
		return []string{"recall_experiences", "assess_cognition", "adopt_experience", "propose_experience"}
	}
	return nil
}

type nativeDispatch struct {
	cfg     *config.Config
	profile config.AgentInfo
	denied  []string
	plan    *modelPlan
	budget  config.Budget
	allow   []string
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
	profile, err := e.DispatchProfile(spec.ProfileID)
	if err != nil || profile.Digest != spec.ProfileDigest || profile.Policy == config.PolicyReadOnly && policy != toolset.PolicyReadOnly {
		return a, nil, dispatch.ErrContract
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
		if spec.SpecVersion == 2 {
			allow = append(allow, "search_text", "find_files", "run_pinned_checks", toolset.ToolReportContractDrift)
			allow = slices.DeleteFunc(allow, func(name string) bool { return !slices.Contains(spec.Candidate.Tools, name) })
			if len(allow) != len(spec.Candidate.Tools) {
				return a, nil, dispatch.ErrContract
			}
		}
		allow = slices.DeleteFunc(allow, func(name string) bool { return slices.Contains(denied, name) })
		if spec.SpecVersion == 2 && len(allow) != len(spec.Candidate.Tools) {
			return a, nil, dispatch.ErrContract
		}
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
	if spec.SpecVersion == 2 {
		pin = append(pin, []byte("\x00v2:private-subject:offline:cold:"+dispatch.CheckSetDigest(spec.Candidate.AllowedChecks))...)
	}
	if chain := cfg.AuxiliaryCandidates("@vision"); len(chain) > 0 && spec.SpecVersion == 2 {
		for _, candidate := range chain {
			m, err := cfg.Resolve(candidate.Model)
			if err != nil {
				return a, nil, err
			}
			pin = append(pin, []byte("\x00vision:"+modelRouteDigest(m))...)
		}
	}
	a.ConfigDigest, a.Model, a.Mode = config.Digest(pin), string(plan.session), plan.grant.Policy
	a.Confirmed, a.Admissible, a.Steer = true, true, true
	return a, &nativeDispatch{cfg: cfg, plan: plan, budget: budget, allow: allow, profile: profile, denied: denied}, nil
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
	candidate    *dispatch.Candidate
	feedback     func(context.Context) (protocol.ToolResult, error)
}

func (d dispatchTools) SentinelSpecs() []protocol.ToolSpec {
	if slices.Contains(d.allow, toolset.ToolReportContractDrift) {
		return []protocol.ToolSpec{toolset.ContractDriftSpec()}
	}
	return nil
}
func (d dispatchTools) Specs(allow []string) []protocol.ToolSpec {
	names := boundChildTools(allow, d.allow)
	specs := d.set.Specs(names)
	if slices.Contains(names, "run_pinned_checks") {
		specs = append(specs, protocol.ToolSpec{Name: "run_pinned_checks", Permission: "read", Description: "Check the current files against the approved checks in isolation. Feedback only; not a final verification.", Parameters: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}})
	}
	return specs
}

func (d dispatchTools) WorkUnitToolsEnabled() bool { return false }

func (d dispatchTools) Execute(ctx context.Context, name string, args map[string]any, output func(protocol.ToolOutput)) (protocol.ToolResult, error) {
	allowed := slices.Contains(d.allow, name)
	switch name {
	case "recall_experiences", "assess_cognition", "adopt_experience", "propose_experience":
	// Only the four explicitly masked tools; never replay an experience.
	case "run_pinned_checks":
		if allowed && len(args) == 0 && d.feedback != nil {
			return d.feedback(ctx)
		}
		allowed = false
	case "read_file", "list_dir", "search_text", "find_files":
		if d.candidate != nil {
			p, _ := args["path"].(string)
			if p == "" {
				p = "."
			}
			_, batch := args["files"]
			allowed = allowed && !batch && (dispatch.InScope(p, d.paths) || dispatch.InScope(p, d.candidate.ReadDeps)) && d.literalPath(p)
		}
	case "write_file", "replace_in_file", "edit_lines":
		path, _ := args["path"].(string)
		allowed = allowed && d.permitsWrite(path) && (d.candidate == nil || !d.candidate.Protected(path))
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
	return d.literalPath(path)
}
func (d dispatchTools) literalPath(path string) bool {
	if !fs.ValidPath(path) || strings.ContainsAny(path, `\:`) {
		return false
	}
	current := d.root
	for part := range strings.SplitSeq(path, "/") {
		if d.candidate != nil && (strings.EqualFold(part, ".git") || strings.EqualFold(part, ".lumencortex")) {
			return false
		}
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
func (e *Engine) prepareNativeDispatch(ctx context.Context, d *nativeDispatch, job dispatch.Job, hooks dispatch.Hooks, root string, baseline repository.DispatchBaseline, start *session.RunStart) (*preparedRun, error) {
	plan := d.plan
	protected := e.protected
	protected.WP8 = true
	id := start.Dispatch.Target.SessionID
	var access toolset.CognitiveAccess
	if job.Order.Limits.Tools > 0 {
		for _, name := range dispatchCognitionTools(job.Order.Cognition(), start.Admission.Enabled) {
			if !slices.Contains(d.denied, name) {
				d.allow = append(d.allow, name)
				access = cognitiveAccess{engine: e, sessionID: id, runID: start.RunID}
			}
		}
	}
	set, err := toolset.New(toolset.Options{Workspace: root, SessionID: id, Policy: plan.grant.Policy, Protected: protected, Cognitive: access,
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
	if d.profile.ID != "" {
		start.AgentID = &d.profile.ID
		opts.SystemPrompt += "\n" + d.profile.Instructions
	}
	if p := plan.resolved.Profile; p != nil {
		opts.MaxSteps, opts.MaxToolCallsPerStep = p.MaxSteps, p.MaxToolCallsPerStep
	}
	tools := dispatchTools{set: set, root: root, allow: d.allow, paths: job.Order.Paths, candidate: job.Order.Candidate}
	if slices.Contains(d.allow, "run_pinned_checks") {
		// Feedback uses the worker's request guard and deadline, never the
		// terminal verification ledger, candidate ref or final certificate.
		tools.feedback = func(ctx context.Context) (protocol.ToolResult, error) {
			if err := hooks.Guard(ctx, ctx.Err); err != nil {
				return protocol.ToolResult{}, err
			}
			w, err := repository.MeasureDispatchWitness(ctx, baseline, job.Order.Spec)
			if err != nil {
				return protocol.ToolResult{Content: `{"error":"candidate outside approved scope"}`, Denied: true}, nil
			}
			t := *start.Dispatch
			created, _, _, err := e.store.VerificationClock(ctx, t)
			if err != nil {
				return protocol.ToolResult{}, err
			}
			sealed, err := repository.SealCandidateTree(ctx, w, t.ID, created)
			if err != nil {
				return protocol.ToolResult{}, err
			}
			c := job.Order.Candidate
			cert, err := e.verifyGroup(ctx, t, c.BaseOID, sealed.CommitOID, c.AllowedChecks)
			if err != nil {
				return protocol.ToolResult{}, err
			}
			passed := make(map[string]bool, len(c.AllowedChecks))
			for i, p := range c.AllowedChecks {
				passed[p.ID] = cert.PassedBitmap&(1<<i) != 0
			}
			raw, err := json.Marshal(passed)
			return protocol.ToolResult{OK: err == nil, Content: string(raw)}, err
		}
	}
	return &preparedRun{engine: e, sessionID: id, runID: start.RunID, admission: *start.Admission, loopOpts: opts,
		loop: agent.Loop{Models: plan.models, Vision: e.visionRoute(d.cfg, plan.models), Snapshots: snapshots, Tools: tools,
			Emit: func(event agent.Event) { e.events.publish(event.Type, event.SessionID, event.Data) },
		}}, nil
}

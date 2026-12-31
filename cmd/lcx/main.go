package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/acp"
	"github.com/edynasty/LumenCortex/internal/acpclient"
	"github.com/edynasty/LumenCortex/internal/cognition"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// processStart anchors LCX_DEADLINE given as a duration: it is read on the monotonic clock.
var processStart = time.Now()

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "lcx:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Probes, ACP and daemon attachments never own an implicit cwd Engine.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--version", "-v", "version":
			return printVersion(os.Stdout, os.Args[1:])
		case "--help", "-h", "help":
			_, err := fmt.Fprintln(os.Stdout, commandHelp)
			return err
		case "update":
			return runUpdate(ctx, os.Args[2:], os.Stdout)
		case "acp":
			if acpclient.Nested() {
				return errors.New("nested lcx acp is not allowed")
			}
			if len(os.Args) != 2 {
				return errors.New("usage: lcx acp")
			}
			// A disconnected client must take the Engine shutdown path even
			// when the first indication is EPIPE on stdout.
			pipeCtx, stopPipe := signal.NotifyContext(ctx, syscall.SIGPIPE)
			defer stopPipe()
			return acp.Serve(pipeCtx, os.Stdin, os.Stdout, os.Stderr, providerFactory)
		case "recovery":
			return runRecoveryCommand(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Stderr)
		case "bot":
			return runBotCommand(ctx, os.Args[2:], os.Stdout, os.Stderr)
		case "goal":
			return runGoalCommand(ctx, os.Args[2:], os.Stdout, os.Stderr)
		case "dispatch":
			return runDispatchCommand(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Stderr)
		case "card", "routine", "notification":
			return runSentinelCommand(ctx, os.Args[1:], os.Stdout, os.Stderr)
		}
	}

	workspace, err := os.Getwd()
	if err != nil {
		return err
	}
	// Configuration checks, schema administration and the daemon must not
	// open an implicit workspace Engine or acquire its database lock.
	if len(os.Args) > 1 && os.Args[1] == "provider" {
		if len(os.Args) > 3 || len(os.Args) == 3 && os.Args[2] != "check" {
			return errors.New("usage: lcx provider [check]")
		}
		if err := preflight(workspace, os.Stderr, true); err != nil {
			return err
		}
		_, err := fmt.Fprintln(os.Stdout, "Default model configuration OK (no request sent)")
		return err
	}
	if len(os.Args) > 1 && os.Args[1] == "db" {
		return runDBCommand(ctx, lcx.Options{Workspace: workspace}, os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "daemon" {
		return runDaemonCommand(ctx, os.Args[2:])
	}
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "models" {
		return runModelsCommand(ctx, workspace, args[1:])
	}
	if len(args) >= 2 && args[0] == "mcp" && args[1] == "catalog" {
		return runCatalogMaintenance(ctx, args[2:])
	}
	var subagents bool
	var effective config.Effective
	if len(args) > 0 && (args[0] == "agent" || args[0] == "resume") {
		cfg, loadErr := config.Load(workspace)
		if loadErr != nil {
			return loadErr
		}
		effective = cfg.Effective()
		subagents = config.Enabled(effective.Features.Subagents, false)
		if raw := strings.TrimSpace(os.Getenv("LCX_SUBAGENTS")); raw != "" {
			subagents, err = strconv.ParseBool(raw)
			if err != nil {
				return errors.New("LCX_SUBAGENTS: expected a boolean (1 or 0)")
			}
		}
	}
	var cogCfg cliCognitionConfig
	if len(args) > 0 && (args[0] == "agent" || args[0] == "resume" ||
		(args[0] == "cognition" && len(args) > 1 && (args[1] == "enable" || args[1] == "maintain"))) {
		cogCfg, err = cognitionConfigFromEnv()
		if err != nil {
			return err
		}
		if strings.TrimSpace(os.Getenv("LCX_COGNITION")) == "" && !config.Enabled(effective.Features.Cognition, true) {
			cogCfg = cliCognitionConfig{}
		}
		cogCfg.firstExitAudit = config.Enabled(effective.Features.FirstExitAudit, false)
		cogCfg.grant = lcx.ConfiguredDebugGrant(effective, false)
	}
	engine, err := lcx.OpenContext(ctx, lcx.Options{Workspace: workspace, ProviderFactory: providerFactory, Eval: evalOptionsFromEnv(), Cognition: cogCfg.Options, Debug: lcx.ConfiguredDebug(effective)})
	if err != nil {
		return err
	}
	defer engine.Close()

	var stopEvents func()
	if envBool("LCX_EVENTS") {
		stopEvents = streamEvents(engine)
		defer stopEvents()
	}

	if len(args) == 2 && args[0] == "health" && args[1] == "--resources" {
		return printJSON(engine.ResourceSnapshot(ctx))
	}
	if len(args) == 0 || args[0] == "health" {
		return printJSON(engine.Health())
	}
	switch args[0] {
	case "harness":
		return runHarnessCommand(ctx, engine, args[1:])
	case "eval":
		return runEvalCommand(ctx, engine, args[1:])
	case "cognition":
		return runCognitionCommand(ctx, engine, cogCfg, args[1:])
	case "session-new":
		parsed, err := parseAgentCommandArgs(args[1:])
		if err != nil {
			return fmt.Errorf("session-new: %w", err)
		}
		h, err := engine.NewSession(ctx, lcx.SessionOptions{Goal: parsed.Goal})
		if err != nil {
			return err
		}
		if parsed.Worktree {
			identity, err := engine.AttachWorktree(ctx, h.ID, parsed.Base)
			if err != nil {
				return err
			}
			return printJSON(map[string]any{"session": h, "runtime": identity})
		}
		return printJSON(h)
	case "sessions":
		items, err := engine.ListSessions(ctx, 50, 0)
		if err != nil {
			return err
		}
		return printJSON(items)
	case "session-delete":
		if len(args) < 2 {
			return fmt.Errorf("usage: lcx session-delete <session-id> %s", cleanupUsage)
		}
		opts, err := parseCleanupFlags(args[2:])
		if err != nil {
			return err
		}
		result, err := engine.DeleteSession(ctx, args[1], opts)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "shell":
		if len(args) < 3 {
			return fmt.Errorf("usage: lcx shell <session-id> <command>")
		}
		h, _, err := engine.Session(ctx, args[1])
		if err != nil {
			return err
		}
		result, err := h.RunShell(ctx, strings.Join(args[2:], " "))
		if err != nil {
			return err
		}
		return printJSON(result)
	case "agent":
		parsed, err := parseAgentCommandArgs(args[1:])
		if err != nil {
			return fmt.Errorf("agent: %w", err)
		}
		if err := preflight(workspace, os.Stderr, true); err != nil {
			return err
		}
		agentOpts, err := agentOptionsFromEnv()
		if err != nil {
			return err
		}
		if !cogCfg.Enabled {
			// Compatibility fast path only; Runtime admission refuses a concurrent
			// enable that lands after this read.
			if err := prepareAgentCognition(ctx, engine, cogCfg, "agent"); err != nil {
				return err
			}
		}
		h, err := engine.NewSession(ctx, lcx.SessionOptions{Goal: parsed.Goal})
		if err != nil {
			return err
		}
		if parsed.Worktree {
			if _, err := engine.AttachWorktree(ctx, h.ID, parsed.Base); err != nil {
				return err
			}
		}
		if cogCfg.Enabled {
			if err := prepareAgentCognition(ctx, engine, cogCfg, "agent"); err != nil {
				// Only this invocation's new, unstarted session is rolled back.
				// Cancellation must not strand it; cleanup failures stay observable.
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				_, cleanupErr := engine.DeleteSession(cleanupCtx, h.ID, lcx.WorktreeCleanup{})
				cancel()
				if cleanupErr != nil {
					return errors.Join(err, fmt.Errorf("agent initialization cleanup (session=%s): %w", h.ID, cleanupErr))
				}
				return err
			}
		}
		// The session is this invocation's and no run has started: a rejected Run
		// posture may discard it. A disabled posture travels to Runtime admission.
		return executeAgentRun(ctx, engine, h.ID, agentOpts, cogCfg, "agent", true, subagents)
	case "resume":
		if len(args) != 2 {
			return fmt.Errorf("usage: lcx resume <session-id>")
		}
		if err := preflight(workspace, os.Stderr, false); err != nil {
			return err
		}
		agentOpts, err := agentOptionsFromEnv()
		if err != nil {
			return err
		}
		if _, _, err := engine.Session(ctx, args[1]); err != nil {
			return err
		}
		if err := prepareAgentCognition(ctx, engine, cogCfg, "resume"); err != nil {
			return err
		}
		// The session runs on its pinned model; the Engine reads it from the session row.
		// A host resume is a fresh admission, never a copy of the stopped Run's posture.
		return executeAgentRun(ctx, engine, args[1], agentOpts, cogCfg, "resume", false, subagents)
	case "delivery-verify":
		if len(args) != 2 {
			return fmt.Errorf("usage: lcx delivery-verify <session-id>")
		}
		result, err := engine.VerifyDelivery(ctx, args[1])
		if err != nil {
			return err
		}
		return printJSON(result)
	case "governor":
		if len(args) < 2 {
			return fmt.Errorf("usage: lcx governor <analyze|plan|validate> [plan.json]")
		}
		switch args[1] {
		case "analyze":
			analysis, err := engine.GovernorAnalyze(ctx, cognition.GovernorAnalyzeOptions{})
			if err != nil {
				return err
			}
			return printJSON(analysis)
		case "plan":
			var curator *cognition.LLMGovernorCurator
			switch {
			case len(args) == 2:
			case len(args) == 3 && args[2] == "--curator":
				var err error
				if curator, err = governorCurator(workspace); err != nil {
					return err
				}
			default:
				return fmt.Errorf("usage: lcx governor plan [--curator]")
			}
			result, err := engine.GovernorPlan(ctx, curator, cognition.GovernorAnalyzeOptions{})
			if err != nil {
				return err
			}
			return printJSON(result)
		case "validate":
			if len(args) != 3 {
				return fmt.Errorf("usage: lcx governor validate <plan.json>")
			}
			raw, err := os.ReadFile(args[2])
			if err != nil {
				return err
			}
			var plan cognition.GovernorPlan
			if err := json.Unmarshal(raw, &plan); err != nil {
				return fmt.Errorf("decode Governor plan: %w", err)
			}
			validation, err := engine.GovernorValidate(ctx, plan)
			if err != nil {
				return err
			}
			return printJSON(validation)
		case "apply":
			return fmt.Errorf("lcx Governor is read-only; use the Node reference runtime for validated graph mutation/apply")
		default:
			return fmt.Errorf("unknown governor command %q (supported: analyze, plan, validate)", args[1])
		}
	case "approve":
		if len(args) < 3 || len(args) > 4 {
			return fmt.Errorf("usage: lcx approve <session-id> <gate-id> [actor]")
		}
		actor := "human"
		if len(args) == 4 {
			actor = args[3]
		}
		result, err := engine.ApproveWorkflowGate(ctx, args[1], args[2], actor)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "worktree":
		return runWorktreeCommand(ctx, engine, args[1:])
	case "skills":
		return runSkillsCommand(engine, args[1:])
	case "agents":
		return listAgents(workspace)
	case "import":
		return runImportCommand(ctx, engine, args[1:])
	case "plugins":
		return runPluginsCommand(ctx, engine, args[1:])
	case "checks":
		return runChecksCommand(ctx, engine, os.Stdout, args[1:])
	default:
		return fmt.Errorf("unknown command %q; see lcx --help", args[0])
	}
}

// agentListing is one row of `lcx agents`: what LCX_AGENT can name and what the agent may do.
// Instructions are reported by size; they are configuration the user already has.
type agentListing struct {
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	Use               config.AgentUse     `json:"use"`
	Policy            string              `json:"policy"`
	Delegation        string              `json:"delegation"`
	Effort            config.Effort       `json:"effort,omitempty"`
	Models            []config.AgentModel `json:"models,omitempty"`
	InstructionsBytes int                 `json:"instructionsBytes,omitempty"`
	Builtin           bool                `json:"builtin"`
	Source            string              `json:"source"`
	Digest            string              `json:"digest"`
}

// listAgents prints the merged agent catalog (ADR-0009) of the workspace.
func listAgents(workspace string) error {
	cfg, err := config.Load(workspace)
	if err != nil {
		return err
	}
	agents := cfg.Effective().Agents
	out := make([]agentListing, 0, len(agents))
	for _, a := range agents {
		out = append(out, agentListing{
			ID: a.ID, Name: a.Name, Use: a.Use, Policy: a.Policy, Delegation: a.Delegation, Effort: a.Effort,
			Models: a.Models, InstructionsBytes: len(a.Instructions), Builtin: a.Builtin, Source: a.Source, Digest: a.Digest,
		})
	}
	return printJSON(out)
}

type agentCommandArgs struct {
	Goal     string
	Worktree bool
	Base     string
}

func parseAgentCommandArgs(args []string) (agentCommandArgs, error) {
	out := agentCommandArgs{
		Worktree: envBool("LCX_AGENT_WORKTREE"),
		Base:     strings.TrimSpace(os.Getenv("LCX_WORKTREE_BASE")),
	}
	if out.Base == "" {
		out.Base = "HEAD"
	}

	positionals := make([]string, 0, len(args))
	for index := 0; index < len(args); index++ {
		value := args[index]
		switch value {
		case "--worktree":
			out.Worktree = true
		case "--no-worktree":
			out.Worktree = false
		case "--base":
			if index+1 >= len(args) {
				return agentCommandArgs{}, fmt.Errorf("--base requires a Git ref")
			}
			index++
			out.Base = strings.TrimSpace(args[index])
			if out.Base == "" {
				return agentCommandArgs{}, fmt.Errorf("--base requires a non-empty Git ref")
			}
			out.Worktree = true
		default:
			if strings.HasPrefix(value, "--") {
				return agentCommandArgs{}, fmt.Errorf("unknown option %q", value)
			}
			positionals = append(positionals, value)
		}
	}
	out.Goal = strings.TrimSpace(strings.Join(positionals, " "))
	if out.Goal == "" {
		return agentCommandArgs{}, fmt.Errorf("usage: <command> [--worktree] [--base REF] <goal>")
	}
	return out, nil
}

func runWorktreeCommand(ctx context.Context, engine *lcx.Engine, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: lcx worktree <status|inspect|attach|plan|apply|remove|conflicts> ...")
	}
	switch args[0] {
	case "status":
		if len(args) != 2 {
			return fmt.Errorf("usage: lcx worktree status <session-id>")
		}
		result, err := engine.SessionRuntime(ctx, args[1])
		if err != nil {
			return err
		}
		return printJSON(result)
	case "inspect":
		if len(args) != 2 {
			return fmt.Errorf("usage: lcx worktree inspect <session-id>")
		}
		result, err := engine.InspectSessionWorktree(ctx, args[1])
		if err != nil {
			return err
		}
		return printJSON(result)
	case "attach":
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf("usage: lcx worktree attach <session-id> [base]")
		}
		base := "HEAD"
		if len(args) == 3 {
			base = args[2]
		}
		result, err := engine.AttachWorktree(ctx, args[1], base)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "plan":
		if len(args) != 2 {
			return fmt.Errorf("usage: lcx worktree plan <session-id>")
		}
		result, err := engine.WorktreeHandoffPlan(ctx, args[1])
		if err != nil {
			return err
		}
		return printJSON(result)
	case "apply":
		if len(args) < 2 || len(args) > 3 || (len(args) == 3 && args[2] != "--yes") {
			return fmt.Errorf("usage: lcx worktree apply <session-id> --yes")
		}
		if len(args) != 3 || args[2] != "--yes" {
			return fmt.Errorf("worktree apply requires --yes")
		}
		result, err := engine.ApplySessionWorktree(ctx, args[1])
		if err != nil {
			return err
		}
		return printJSON(result)
	case "remove":
		if len(args) < 2 {
			return fmt.Errorf("usage: lcx worktree remove <session-id> %s", cleanupUsage)
		}
		opts, err := parseCleanupFlags(args[2:])
		if err != nil {
			return err
		}
		result, err := engine.RemoveSessionWorktree(ctx, args[1], opts)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "conflicts":
		if len(args) != 1 {
			return fmt.Errorf("usage: lcx worktree conflicts")
		}
		result, err := engine.WorktreeConflicts(ctx)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "quarantine":
		return runWorktreeQuarantineCommand(ctx, engine, args[1:])
	default:
		return fmt.Errorf("unknown worktree command %q (supported: status, inspect, attach, plan, apply, remove, conflicts, quarantine)", args[0])
	}
}

func runWorktreeQuarantineCommand(ctx context.Context, engine *lcx.Engine, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: lcx worktree quarantine <list|inspect|prune> ... (restore and purge are refused)")
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return fmt.Errorf("usage: lcx worktree quarantine list")
		}
		report, err := engine.QuarantineVault(ctx)
		if err != nil {
			return err
		}
		return printJSON(report)
	case "inspect":
		if len(args) != 2 {
			return fmt.Errorf("usage: lcx worktree quarantine inspect <quarantine-id>")
		}
		item, err := engine.InspectQuarantinedWorktree(ctx, args[1])
		if err != nil {
			return err
		}
		return printJSON(item)
	case "restore":
		// Kept so an old script receives ErrQuarantineRestoreUnsupported rather than "unknown command":
		// DT04-CR-19 Sol Option A refuses automated POSIX directory restore before any filesystem move.
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf("usage: lcx worktree quarantine inspect <quarantine-id> (automated restore is not supported; use trusted local filesystem recovery)")
		}
		dest := ""
		if len(args) == 3 {
			dest = args[2]
		}
		restored, err := engine.RestoreQuarantinedWorktree(ctx, args[1], dest)
		if err != nil {
			return err
		}
		return printJSON(map[string]string{"id": args[1], "restoredPath": restored})
	case "purge":
		// Kept so an old script gets the reason rather than "unknown command": Core never destroys vaulted data.
		if len(args) < 2 {
			return fmt.Errorf("usage: lcx worktree quarantine inspect <quarantine-id> (purge is not supported)")
		}
		return engine.PurgeQuarantinedWorktree(ctx, args[1], "")
	case "prune":
		if len(args) != 1 {
			return fmt.Errorf("usage: lcx worktree quarantine prune")
		}
		res, err := engine.PruneQuarantinedWorktrees(ctx)
		if err != nil {
			return err
		}
		return printJSON(res)
	default:
		return fmt.Errorf("unknown worktree quarantine command %q (supported: list, inspect, prune; restore and purge are refused)", args[0])
	}
}

const cleanupUsage = "[--expect <head> <status-digest> | --keep-branch [<head> <status-digest>] | --discard <head> <status-digest>]"

// parseCleanupFlags reads the ADR-0005 cleanup options. --expect, --keep-branch <head> <status-digest>,
// and --discard repeat the head and status digest printed by `worktree inspect`, so they act only on what was shown.
func parseCleanupFlags(args []string) (lcx.WorktreeCleanup, error) {
	switch {
	case len(args) == 0:
		return lcx.WorktreeCleanup{}, nil
	case len(args) == 3 && args[0] == "--expect":
		return lcx.WorktreeCleanup{Expect: &lcx.WorktreeExpectation{Head: args[1], StatusDigest: args[2]}}, nil
	case len(args) == 1 && args[0] == "--keep-branch":
		return lcx.WorktreeCleanup{KeepBranch: true}, nil
	case len(args) == 3 && args[0] == "--keep-branch":
		return lcx.WorktreeCleanup{KeepBranch: true, Expect: &lcx.WorktreeExpectation{Head: args[1], StatusDigest: args[2]}}, nil
	case len(args) == 3 && args[0] == "--discard":
		return lcx.WorktreeCleanup{Discard: &lcx.WorktreeDiscard{ExpectHead: args[1], ExpectStatusDigest: args[2]}}, nil
	}
	return lcx.WorktreeCleanup{}, fmt.Errorf("expected %s", cleanupUsage)
}

func runSkillsCommand(engine *lcx.Engine, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: lcx skills <list|show|save|enable|disable|delete> ...")
	}
	switch args[0] {
	case "list":
		if len(args) > 2 {
			return fmt.Errorf("usage: lcx skills list [effective|global|project]")
		}
		scope := "effective"
		if len(args) == 2 {
			scope = args[1]
		}
		items, err := engine.Skills(scope)
		if err != nil {
			return err
		}
		return printJSON(items)
	case "show":
		if len(args) != 3 {
			return fmt.Errorf("usage: lcx skills show <global|project> <id>")
		}
		content, err := engine.SkillContent(args[1], args[2])
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"scope": args[1], "id": args[2], "content": content})
	case "save":
		if len(args) != 4 {
			return fmt.Errorf("usage: lcx skills save <global|project> <id> <skill.md>")
		}
		raw, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		if err := engine.SaveSkill(args[1], args[2], string(raw)); err != nil {
			return err
		}
		return printJSON(map[string]any{"saved": true, "scope": args[1], "id": args[2]})
	case "enable", "disable":
		if len(args) != 3 {
			return fmt.Errorf("usage: lcx skills %s <global|project> <id>", args[0])
		}
		enabled := args[0] == "enable"
		if err := engine.SetSkillEnabled(args[1], args[2], enabled); err != nil {
			return err
		}
		return printJSON(map[string]any{"scope": args[1], "id": args[2], "enabled": enabled})
	case "delete":
		if len(args) != 3 {
			return fmt.Errorf("usage: lcx skills delete <global|project> <id>")
		}
		if err := engine.DeleteSkill(args[1], args[2]); err != nil {
			return err
		}
		return printJSON(map[string]any{"deleted": true, "scope": args[1], "id": args[2]})
	default:
		return fmt.Errorf("unknown skills command %q (supported: list, show, save, enable, disable, delete)", args[0])
	}
}

func agentOptionsFromEnv() (lcx.AgentOptions, error) {
	var moveLight *bool
	if raw := strings.TrimSpace(os.Getenv("LCX_MOVE_LIGHT")); raw != "" {
		if raw != "0" && raw != "1" {
			return lcx.AgentOptions{}, errors.New("LCX_MOVE_LIGHT: expected 0 or 1")
		}
		enabled := raw == "1"
		moveLight = &enabled
	}
	policy := strings.TrimSpace(os.Getenv("LCX_POLICY"))
	if policy == "" {
		policy = "read-only"
	}
	maxSteps, err := envInt("LCX_MAX_STEPS", config.DefaultMaxSteps, -1)
	if err != nil {
		return lcx.AgentOptions{}, err
	}
	maxTokens, err := envInt("LCX_MAX_TOKENS", 0, 0)
	if err != nil {
		return lcx.AgentOptions{}, err
	}
	maxToolCalls, err := envInt("LCX_MAX_TOOL_CALLS_PER_STEP", 0, -1)
	if err != nil {
		return lcx.AgentOptions{}, err
	}
	// Both CLI spellings mean no per-step override. Passing -1 through
	// would bypass a configured model profile's batch limit.
	maxToolCalls = max(0, maxToolCalls)
	var workflow []byte
	if path := strings.TrimSpace(os.Getenv("LCX_WORKFLOW")); path != "" {
		var err error
		workflow, err = os.ReadFile(path)
		if err != nil {
			return lcx.AgentOptions{}, fmt.Errorf("read LCX_WORKFLOW %q: %w", path, err)
		}
	}
	var workUnits []byte
	if path := strings.TrimSpace(os.Getenv("LCX_WORK_UNITS")); path != "" {
		var err error
		workUnits, err = os.ReadFile(path)
		if err != nil {
			return lcx.AgentOptions{}, fmt.Errorf("read LCX_WORK_UNITS %q: %w", path, err)
		}
	}
	var delivery *lcx.DeliveryContract
	if path := strings.TrimSpace(os.Getenv("LCX_DELIVERY")); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return lcx.AgentOptions{}, fmt.Errorf("read LCX_DELIVERY: %w", err)
		}
		delivery = &lcx.DeliveryContract{}
		if err := json.Unmarshal(raw, delivery); err != nil {
			return lcx.AgentOptions{}, fmt.Errorf("decode LCX_DELIVERY: %w", err)
		}
		if err := delivery.Validate(); err != nil {
			return lcx.AgentOptions{}, err
		}
	}
	deadline, err := deadlineFromEnv(processStart)
	if err != nil {
		return lcx.AgentOptions{}, err
	}
	reserve := 0
	if value := strings.TrimSpace(os.Getenv("LCX_DEADLINE_RESERVE")); value != "" {
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 {
			return lcx.AgentOptions{}, fmt.Errorf("LCX_DEADLINE_RESERVE %q: want a positive Go duration such as 90s", value)
		}
		reserve = int(d.Round(time.Second) / time.Second)
	}
	budget, err := budgetFromEnv()
	if err != nil {
		return lcx.AgentOptions{}, err
	}
	var retry *config.Retry
	if envBool("LCX_DISABLE_RETRIES") {
		retry = &config.Retry{Disabled: true}
	}
	return lcx.AgentOptions{
		Agent:                  strings.TrimSpace(os.Getenv("LCX_AGENT")),
		MoveLight:              moveLight,
		EvalEnabled:            envBool("LCX_EVAL_ENABLED"),
		Policy:                 policy,
		MaxSteps:               maxSteps,
		MaxTokens:              maxTokens,
		MaxToolCallsPerStep:    maxToolCalls,
		Effort:                 config.Effort(strings.TrimSpace(os.Getenv("LCX_EFFORT"))),
		Workflow:               workflow,
		WorkUnits:              workUnits,
		Delivery:               delivery,
		Deadline:               deadline,
		DeadlineReserveSeconds: reserve,
		Budget:                 budget,
		Retry:                  retry,
	}, nil
}

// budgetFromEnv reads the run's budget (ADR-0019 §6): LCX_MAX_TOOL_CALLS, LCX_MAX_MODEL_REQUESTS and
// LCX_TOKEN_BUDGET as positive integers, LCX_COST_WARNING_USD and LCX_COST_LIMIT_USD as positive
// numbers. Unset leaves execution.budget of the global file; a malformed value is an error, never
// silently no limit.
func budgetFromEnv() (*config.Budget, error) {
	var b config.Budget
	set := false
	for _, v := range []struct {
		name string
		dst  *int64
	}{{"LCX_TOKEN_BUDGET", &b.TokenBudget}} {
		if value := strings.TrimSpace(os.Getenv(v.name)); value != "" {
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("%s %q: want a positive integer", v.name, value)
			}
			*v.dst, set = n, true
		}
	}
	for _, v := range []struct {
		name string
		dst  *int
	}{{"LCX_MAX_TOOL_CALLS", &b.MaxToolCalls}, {"LCX_MAX_MODEL_REQUESTS", &b.MaxModelRequests}} {
		if value := strings.TrimSpace(os.Getenv(v.name)); value != "" {
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("%s %q: want a positive integer", v.name, value)
			}
			*v.dst, set = n, true
		}
	}
	for _, v := range []struct {
		name string
		dst  *float64
	}{{"LCX_COST_WARNING_USD", &b.CostWarningUSD}, {"LCX_COST_LIMIT_USD", &b.CostLimitUSD}} {
		if value := strings.TrimSpace(os.Getenv(v.name)); value != "" {
			n, err := strconv.ParseFloat(value, 64)
			if err != nil || !(n > 0) || math.IsInf(n, 0) {
				return nil, fmt.Errorf("%s %q: want a positive number of US dollars", v.name, value)
			}
			*v.dst, set = n, true
		}
	}
	if !set {
		return nil, nil
	}
	return &b, nil
}

// deadlineFromEnv reads LCX_DEADLINE (ADR-0019 §2): a Go duration counted from start (the process start,
// on the monotonic clock), or an RFC 3339 time. Unset is no deadline; anything else is an error, never
// silently no deadline.
func deadlineFromEnv(start time.Time) (*time.Time, error) {
	value := strings.TrimSpace(os.Getenv("LCX_DEADLINE"))
	if value == "" {
		return nil, nil
	}
	if d, err := time.ParseDuration(value); err == nil {
		if d <= 0 {
			return nil, fmt.Errorf("LCX_DEADLINE %q: a duration must be positive", value)
		}
		at := start.Add(d)
		return &at, nil
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, fmt.Errorf("LCX_DEADLINE %q: want a Go duration from process start (870s) or an RFC 3339 time", value)
	}
	return &at, nil
}

func streamEvents(engine *lcx.Engine) func() {
	events, stop := engine.Events(256)
	go func() {
		enc := json.NewEncoder(os.Stderr)
		for event := range events {
			_ = enc.Encode(event)
		}
	}()
	return stop
}

func envBool(name string) bool {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return false
	}
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}

// Only an omitted limit takes the default: a typo must not remove a run's cap.
func envInt(name string, fallback, minimum int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < minimum {
		return 0, fmt.Errorf("%s: expected an integer >= %d", name, minimum)
	}
	return parsed, nil
}

// printRunResult prints the result of a run that reached an exit, an interrupted or failed one too, so
// its status and spend are on stdout; the run's error still makes the exit code non-zero. A run that
// never started (no session in the result) prints nothing.
func printRunResult(result lcx.AgentResult, err error) error {
	if result.SessionID != "" {
		if printErr := printJSON(result); err == nil {
			return printErr
		}
	}
	return err
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

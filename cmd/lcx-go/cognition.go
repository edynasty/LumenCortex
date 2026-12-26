package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/config"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

const (
	cognitionUsage          = "usage: lcx-go cognition <status|enable|maintain|read|assess|experience|recall-experiences|context-graph|scope>"
	cognitionAssessUsage    = "usage: lcx-go cognition assess --session <session-id> [--query <text>] [node-id...]"
	cognitionExpUsage       = "usage: lcx-go cognition experience --session <reader-session-id> <experience-id> [version]"
	cognitionRecallExpUsage = "usage: lcx-go cognition recall-experiences --session <reader-session-id> <query> [limit]"
)

// cliCognitionConfig holds parsed CLI cognition settings.
// Options.Auto passed to lcx.OpenContext stays false in one-shot CLI processes so
// background maintenance never races defer engine.Close() / stopCognition(). When
// AutoMaintain (LCX_COGNITION_AUTO=1) is requested, executeAgentRun runs a bounded
// MaintainCognition pass synchronously before engine.Close().
// The setting is an explicit Run posture (SOL-CR-004): Runtime admission resolves it
// against durable enablement, never a separate CLI state read.
type cliCognitionConfig struct {
	Enabled        bool
	AutoMaintain   bool
	Options        *lcx.CognitionOptions
	firstExitAudit bool
	grant          lcx.DebugGrant
}

func cognitionConfigFromEnv() (cliCognitionConfig, error) {
	enabled := true
	if raw := strings.TrimSpace(os.Getenv("LCX_COGNITION")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return cliCognitionConfig{}, fmt.Errorf("LCX_COGNITION: invalid boolean %q", raw)
		}
		enabled = parsed
	}

	var opts lcx.CognitionOptions
	if raw := strings.TrimSpace(os.Getenv("LCX_COGNITION_MAINTAINER")); raw != "" {
		ref := config.ModelRef(raw)
		if _, _, ok := ref.Split(); !ok {
			return cliCognitionConfig{}, fmt.Errorf("LCX_COGNITION_MAINTAINER: %q must be provider/model", raw)
		}
		opts.Maintainer = ref
	}

	autoMaintain := false
	if raw := strings.TrimSpace(os.Getenv("LCX_COGNITION_AUTO")); raw != "" {
		auto, err := strconv.ParseBool(raw)
		if err != nil {
			return cliCognitionConfig{}, fmt.Errorf("LCX_COGNITION_AUTO: invalid boolean %q", raw)
		}
		autoMaintain = auto
	}

	if raw := strings.TrimSpace(os.Getenv("LCX_COGNITION_MAX_STEPS")); raw != "" {
		steps, err := strconv.Atoi(raw)
		if err != nil || steps <= 0 {
			return cliCognitionConfig{}, fmt.Errorf("LCX_COGNITION_MAX_STEPS: must be a positive integer, got %q", raw)
		}
		opts.MaxSteps = steps
	}

	if raw := strings.TrimSpace(os.Getenv("LCX_COGNITION_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return cliCognitionConfig{}, fmt.Errorf("LCX_COGNITION_TIMEOUT: must be a positive duration, got %q", raw)
		}
		opts.Timeout = d
	}

	if !enabled {
		return cliCognitionConfig{Enabled: false}, nil
	}
	return cliCognitionConfig{
		Enabled:      true,
		AutoMaintain: autoMaintain,
		Options:      &opts,
	}, nil
}

// cognitionMode maps the CLI setting to the explicit per-Run posture passed to
// Runtime admission. Enabled and disabled are both explicit; there is no CLI-side
// decision and no best-effort opt-out (SOL-CR-004).
func (c cliCognitionConfig) cognitionMode() lcx.CognitionMode {
	if c.Enabled {
		return lcx.CognitionEnabled
	}
	return lcx.CognitionDisabled
}

// prepareAgentCognition commits durable EnableCognition after the agent session exists,
// and, for a disabled invocation, applies a compatibility preflight: an already-observed
// durable enablement cannot be undone (no disable API), so refusing before setup is sound
// but not the guarantee. An enable that lands after this read is rejected atomically by
// Runtime admission, which owns the Run's posture (SOL-CR-004).
func prepareAgentCognition(ctx context.Context, engine *lcx.Engine, cfg cliCognitionConfig, command string) error {
	if cfg.Enabled {
		if err := engine.EnableCognition(ctx); err != nil {
			return fmt.Errorf("%s cognition: %w", command, err)
		}
		return nil
	}
	_, err := engine.CognitionState(ctx)
	if errors.Is(err, lcx.ErrCognitionDisabled) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s cognition state: %w", command, err)
	}
	return fmt.Errorf("%s: LCX_COGNITION=0 refused because persistent cognition is already enabled in workspace database %s; use a fresh XDG_STATE_HOME or run with cognition enabled", command, engine.Health().Database)
}

// cognitionPostureError reports a rejected Run posture. ErrCognitionPostureConflict means
// durable enablement won the admission against an explicit disabled request, so the
// user-facing refusal keeps the LCX_COGNITION=0 explanation the CLI always printed.
func cognitionPostureError(engine *lcx.Engine, command string, cfg cliCognitionConfig, err error) error {
	if cfg.Enabled || !errors.Is(err, lcx.ErrCognitionPostureConflict) {
		return fmt.Errorf("%s cognition: %w", command, err)
	}
	return fmt.Errorf("%s: LCX_COGNITION=0 refused because persistent cognition is already enabled in workspace database %s; use a fresh XDG_STATE_HOME or run with cognition enabled: %w", command, engine.Health().Database, err)
}

// executeAgentRun runs one agent invocation under the posture it was admitted with.
// command names the invocation for errors; unstartedSession is true only for a session
// this invocation created and has not started, so admission cleanup cannot discard a
// resumed or already-running session.
func executeAgentRun(ctx context.Context, engine *lcx.Engine, sessionID string, agentOpts lcx.AgentOptions, cfg cliCognitionConfig, command string, unstartedSession, subagents bool) error {
	// Runtime admission, before Reconcile, constraints, auto-effort and models, resolves
	// this explicit mode against durable enablement and binds it to the Run.
	agentOpts.Cognition = cfg.cognitionMode()
	// RunAgent's deadline context ends with that call. Keep the host's same
	// absolute deadline in force for the synchronous secondary maintenance pass.
	if agentOpts.Deadline != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, *agentOpts.Deadline)
		defer cancel()
	}
	if envBool("LCX_DELIVERY_STOP_HOOK") {
		if err := engine.RegisterLifecycleHook(deliveryStopHook{engine: engine, deadline: agentOpts.Deadline}); err != nil {
			return err
		}
	}
	audit := cfg.firstExitAudit
	if raw := os.Getenv("LCX_FIRST_EXIT_AUDIT"); raw != "" {
		audit = raw == "1"
	}
	if !agentOpts.Interactive && audit {
		if err := engine.RegisterLifecycleHook(&firstExitAuditHook{sessionID: sessionID, deadline: agentOpts.Deadline}); err != nil {
			return err
		}
	}
	if cfg.grant.Enabled {
		if err := engine.SetDebugGrant(ctx, sessionID, cfg.grant); err != nil {
			return err
		}
	}
	agentOpts.Subagents = &subagents
	result, err := engine.RunAgent(ctx, sessionID, agentOpts)
	if errors.Is(err, lcx.ErrCognitionPostureConflict) {
		err = cognitionPostureError(engine, command, cfg, err)
		if unstartedSession {
			// Runtime rejected admission before any run started. Cleanup is bounded and
			// cancellation-proof; DiscardUnstartedSession refuses a session another
			// person started, and a resumed session never reaches this branch.
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_, cleanupErr := engine.DiscardUnstartedSession(cleanupCtx, sessionID, lcx.WorktreeCleanup{})
			cancel()
			if cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("agent admission cleanup (session=%s): %w", sessionID, cleanupErr))
			}
		}
	}
	if cfg.Enabled && cfg.AutoMaintain && ctx.Err() == nil && (result.Status == "completed" || result.Status == "failed") {
		if report, maintErr := engine.MaintainCognition(ctx); maintErr != nil && !errors.Is(maintErr, lcx.ErrCognitionDisabled) {
			fmt.Fprintf(os.Stderr, "lcx-go: cognitive maintenance warning (session=%s): %v\n", report.MaintenanceSessionID, maintErr)
		}
	}
	return printRunResult(result, err)
}

func runCognitionCommand(ctx context.Context, engine *lcx.Engine, cfg cliCognitionConfig, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("cognition: %s", cognitionUsage)
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return fmt.Errorf("usage: lcx-go cognition status")
		}
		st, err := engine.CognitionState(ctx)
		if errors.Is(err, lcx.ErrCognitionDisabled) {
			return printJSON(map[string]any{"enabled": false})
		}
		if err != nil {
			return fmt.Errorf("cognition status: %w", err)
		}
		return printJSON(map[string]any{"enabled": true, "state": st})
	case "enable":
		if len(args) != 1 {
			return fmt.Errorf("usage: lcx-go cognition enable")
		}
		if !cfg.Enabled {
			return fmt.Errorf("cognition enable: refused when LCX_COGNITION=0")
		}
		if err := engine.EnableCognition(ctx); err != nil {
			return fmt.Errorf("cognition enable: %w", err)
		}
		st, err := engine.CognitionState(ctx)
		if err != nil {
			return fmt.Errorf("cognition enable: %w", err)
		}
		return printJSON(map[string]any{"enabled": true, "state": st})
	case "maintain":
		if len(args) != 1 {
			return fmt.Errorf("usage: lcx-go cognition maintain")
		}
		if !cfg.Enabled {
			return fmt.Errorf("cognition maintain: refused when LCX_COGNITION=0")
		}
		report, err := engine.MaintainCognition(ctx)
		if err != nil {
			return fmt.Errorf("cognition maintain: %w", err)
		}
		return printJSON(report)
	case "read":
		if len(args) > 2 {
			return fmt.Errorf("usage: lcx-go cognition read [ref]")
		}
		ref := ""
		if len(args) == 2 {
			ref = args[1]
		}
		out, err := engine.ReadKnowledge(ctx, ref)
		if err != nil {
			return fmt.Errorf("cognition read: %w", err)
		}
		return printJSON(out)
	case "assess":
		sessionID, query, ids, err := parseCognitionAssessArgs(args[1:])
		if err != nil {
			return fmt.Errorf("cognition assess: %w", err)
		}
		out, err := engine.AssessCognition(ctx, sessionID, query, ids)
		if err != nil {
			return fmt.Errorf("cognition assess: %w", err)
		}
		return printJSON(out)
	case "experience":
		sessionID, expID, version, err := parseCognitionExperienceArgs(args[1:])
		if err != nil {
			return fmt.Errorf("cognition experience: %w", err)
		}
		out, err := engine.ReadExperience(ctx, sessionID, expID, version)
		if err != nil {
			return fmt.Errorf("cognition experience: %w", err)
		}
		return printJSON(out)
	case "recall-experiences":
		sessionID, query, limit, err := parseCognitionRecallExpArgs(args[1:])
		if err != nil {
			return fmt.Errorf("cognition recall-experiences: %w", err)
		}
		out, err := engine.RecallExperiences(ctx, sessionID, query, limit)
		if err != nil {
			return fmt.Errorf("cognition recall-experiences: %w", err)
		}
		return printJSON(out)
	case "context-graph":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("usage: lcx-go cognition context-graph <session-id>")
		}
		out, err := engine.GetContextGraph(ctx, strings.TrimSpace(args[1]))
		if err != nil {
			return fmt.Errorf("cognition context-graph: %w", err)
		}
		return printJSON(out)
	case "scope":
		if len(args) != 3 || strings.TrimSpace(args[1]) == "" || strings.TrimSpace(args[2]) == "" {
			return fmt.Errorf("usage: lcx-go cognition scope <session-id> <project|workspace|session|reader|source>")
		}
		out, err := engine.CognitiveScopeFor(ctx, strings.TrimSpace(args[1]), strings.TrimSpace(args[2]))
		if err != nil {
			return fmt.Errorf("cognition scope: %w", err)
		}
		return printJSON(out)
	default:
		return fmt.Errorf("cognition: unknown subcommand %q; %s", args[0], cognitionUsage)
	}
}

func parseCognitionAssessArgs(args []string) (sessionID, query string, ids []string, err error) {
	var sessionSeen, querySeen bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--session":
			if sessionSeen {
				return "", "", nil, fmt.Errorf("duplicate --session; %s", cognitionAssessUsage)
			}
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", "", nil, fmt.Errorf("--session needs a value; %s", cognitionAssessUsage)
			}
			sessionID = args[i+1]
			sessionSeen = true
			i++
		case strings.HasPrefix(arg, "--session="):
			if sessionSeen {
				return "", "", nil, fmt.Errorf("duplicate --session; %s", cognitionAssessUsage)
			}
			sessionID = strings.TrimPrefix(arg, "--session=")
			if strings.HasPrefix(sessionID, "-") {
				return "", "", nil, fmt.Errorf("--session needs a valid session id; %s", cognitionAssessUsage)
			}
			sessionSeen = true
		case arg == "--query":
			if querySeen {
				return "", "", nil, fmt.Errorf("duplicate --query; %s", cognitionAssessUsage)
			}
			if i+1 >= len(args) {
				return "", "", nil, fmt.Errorf("--query needs a value; %s", cognitionAssessUsage)
			}
			query = args[i+1]
			querySeen = true
			i++
		case strings.HasPrefix(arg, "--query="):
			if querySeen {
				return "", "", nil, fmt.Errorf("duplicate --query; %s", cognitionAssessUsage)
			}
			query = strings.TrimPrefix(arg, "--query=")
			querySeen = true
		case strings.HasPrefix(arg, "-"):
			return "", "", nil, fmt.Errorf("unknown flag %q; %s", arg, cognitionAssessUsage)
		default:
			ids = append(ids, arg)
		}
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", "", nil, fmt.Errorf("--session is required; %s", cognitionAssessUsage)
	}
	return sessionID, query, ids, nil
}

func parseCognitionExperienceArgs(args []string) (sessionID, expID string, version int64, err error) {
	var pos []string
	var sessionSeen bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--session":
			if sessionSeen {
				return "", "", 0, fmt.Errorf("duplicate --session; %s", cognitionExpUsage)
			}
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", "", 0, fmt.Errorf("--session needs a value; %s", cognitionExpUsage)
			}
			sessionID = args[i+1]
			sessionSeen = true
			i++
		case strings.HasPrefix(arg, "--session="):
			if sessionSeen {
				return "", "", 0, fmt.Errorf("duplicate --session; %s", cognitionExpUsage)
			}
			sessionID = strings.TrimPrefix(arg, "--session=")
			if strings.HasPrefix(sessionID, "-") {
				return "", "", 0, fmt.Errorf("--session needs a valid session id; %s", cognitionExpUsage)
			}
			sessionSeen = true
		case strings.HasPrefix(arg, "-"):
			return "", "", 0, fmt.Errorf("unknown flag %q; %s", arg, cognitionExpUsage)
		default:
			pos = append(pos, arg)
		}
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || len(pos) < 1 || len(pos) > 2 || strings.TrimSpace(pos[0]) == "" {
		return "", "", 0, errors.New(cognitionExpUsage)
	}
	expID = strings.TrimSpace(pos[0])
	if len(pos) == 2 {
		v, parseErr := strconv.ParseInt(pos[1], 10, 64)
		if parseErr != nil || v < 0 {
			return "", "", 0, fmt.Errorf("invalid version %q; %s", pos[1], cognitionExpUsage)
		}
		version = v
	}
	return sessionID, expID, version, nil
}

func parseCognitionRecallExpArgs(args []string) (sessionID, query string, limit int, err error) {
	limit = 8
	var pos []string
	var sessionSeen bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--session":
			if sessionSeen {
				return "", "", 0, fmt.Errorf("duplicate --session; %s", cognitionRecallExpUsage)
			}
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", "", 0, fmt.Errorf("--session needs a value; %s", cognitionRecallExpUsage)
			}
			sessionID = args[i+1]
			sessionSeen = true
			i++
		case strings.HasPrefix(arg, "--session="):
			if sessionSeen {
				return "", "", 0, fmt.Errorf("duplicate --session; %s", cognitionRecallExpUsage)
			}
			sessionID = strings.TrimPrefix(arg, "--session=")
			if strings.HasPrefix(sessionID, "-") {
				return "", "", 0, fmt.Errorf("--session needs a valid session id; %s", cognitionRecallExpUsage)
			}
			sessionSeen = true
		case strings.HasPrefix(arg, "-"):
			return "", "", 0, fmt.Errorf("unknown flag %q; %s", arg, cognitionRecallExpUsage)
		default:
			pos = append(pos, arg)
		}
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || len(pos) < 1 || len(pos) > 2 {
		return "", "", 0, errors.New(cognitionRecallExpUsage)
	}
	query = pos[0]
	if len(pos) == 2 {
		n, parseErr := strconv.Atoi(pos[1])
		if parseErr != nil || n < 1 || n > 20 {
			return "", "", 0, fmt.Errorf("limit must be 1..20, got %q; %s", pos[1], cognitionRecallExpUsage)
		}
		limit = n
	}
	return sessionID, query, limit, nil
}

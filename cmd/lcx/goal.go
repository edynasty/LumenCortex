package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/edynasty/LumenCortex/host"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/hostclient"
)

const goalUsage = `usage: lcx goal <command> --bot BOT [flags]
  create --mode continuous|watch --objective TEXT --acceptance FILE
         [--binding ID] [--session ID --event TYPE] LIMITS
  list [--after GOAL_ID] [--limit N]
  status GOAL_ID
  authorize|pause|resume|cancel GOAL_ID --revision N
  attempts|evidence|decisions GOAL_ID [--after FENCE] [--limit N]
  budget GOAL_ID
  budget update GOAL_ID --revision N LIMITS
  effects GOAL_ID
  effect inspect GOAL_ID --revision N
  effect resolve GOAL_ID --revision N --attempt ID --execution ID
         --resolution applied|not_applied|abandon
  continuous get GOAL_ID
  continuous set GOAL_ID --revision N --enabled true|false

LIMITS: --max-attempts N --max-requests N --max-tools N --max-active-time 5m
        --deadline RFC3339_OR_DURATION (e.g. 1h). All required; 0 tools denies tools.
Acceptance is a JSON object, e.g. {"requiredKeys":["result"]}. Other checks:
finalSha256 (sha256:HEX), verification and delivery. Creation makes a draft.
Watch requires --session and --event (exact durable type). Use a manual turn
or continuous control session without a binding in the same Home under the
same issuer, or a workspace session with --binding and events.session.history.v1.
Use the Goal revision from status, even for policy changes. Increasing a
paused or exhausted budget does not resume it. Resolving an effect never
repeats it. Enabling continuous execution does not authorize a Goal.

Requires a running daemon, LCX_DAEMON_TOKEN and the enabled bot's issuer.
Grant goal.inspect.v1 for reads, goal.manage.v1 for management and
goal.authorize.v1 for authorization, budget increases and effect resolution.
Authorize and resume require both management and authorization. Creation,
authorization and resume also require bot.interact.v1 and bot.memory.read.v1.
Profile flags: --profile, --runtime-dir, --state-dir. New mutations print
--command-namespace NS --command-id ID to stderr before submission. Retry
with both flags and the original arguments, revision and file contents.
Relative deadlines are anchored to the generated ID. With custom IDs use
an absolute deadline. Never retry uncertain work with a fresh ID.`

var goalMethods = map[string]string{
	"create": hostapi.MethodGoalCreate, "authorize": hostapi.MethodGoalAuthorize,
	"status": hostapi.MethodGoalGet, "list": hostapi.MethodGoalList,
	"pause": hostapi.MethodGoalPause, "resume": hostapi.MethodGoalResume, "cancel": hostapi.MethodGoalCancel,
	"attempts": hostapi.MethodGoalAttempts, "evidence": hostapi.MethodGoalEvidence, "decisions": hostapi.MethodGoalDecisions,
	"budget": hostapi.MethodGoalBudgetGet, "budget update": hostapi.MethodGoalBudgetUpdate,
	"effects": hostapi.MethodGoalEffects, "effect inspect": hostapi.MethodGoalEffectInspect, "effect resolve": hostapi.MethodGoalEffectResolve,
	"continuous get": hostapi.MethodSessionContinuousGet, "continuous set": hostapi.MethodSessionContinuousSet,
}

type goalInvocation struct {
	botRPC
	botID, goalID                      string
	revision                           int64
	create                             hostapi.GoalCreateRequest
	afterID                            string
	afterFence                         int64
	limit                              int
	attemptID, executionID, resolution string
	enabled                            string
}

func runGoalCommand(ctx context.Context, args []string, out, refs io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		_, err := fmt.Fprintln(out, goalUsage)
		return err
	}
	g, err := parseGoalCommand(args)
	if err != nil {
		return err
	}
	return g.run(ctx, out, refs, g.invoke)
}

func parseGoalCommand(args []string) (*goalInvocation, error) {
	usage := errors.New(goalUsage)
	if len(args) == 0 {
		return nil, usage
	}
	action, args := args[0], args[1:]
	if len(args) > 0 && (action == "effect" || action == "continuous" || action == "budget" && args[0] == "update") {
		action, args = action+" "+args[0], args[1:]
	}
	method, ok := hostapi.LookupMethod(goalMethods[action])
	if !ok {
		return nil, usage
	}
	fs := flag.NewFlagSet("goal "+action, flag.ContinueOnError)
	g := &goalInvocation{}
	g.bind(fs, method)
	fs.StringVar(&g.botID, "bot", "", "enabled bot ID")
	cas := method.Kind == hostapi.KindCommand && method.Name != hostapi.MethodGoalCreate
	if cas {
		fs.Int64Var(&g.revision, "revision", 0, "expected Goal revision")
	}
	var acceptance, deadline string
	var active time.Duration
	p := &g.create
	switch method.Name {
	case hostapi.MethodGoalCreate:
		fs.StringVar(&p.Mode, "mode", "", "continuous or watch")
		fs.StringVar(&p.Objective, "objective", "", "owner objective")
		fs.StringVar(&acceptance, "acceptance", "", "acceptance JSON file")
		fs.StringVar(&p.BindingID, "binding", "", "binding ID")
		fs.StringVar(&p.Source, "session", "", "watch source session ID")
		fs.StringVar(&p.EventType, "event", "", "exact event type")
		fallthrough
	case hostapi.MethodGoalBudgetUpdate:
		fs.Int64Var(&p.Limits.Attempts, "max-attempts", 0, "attempt limit")
		fs.Int64Var(&p.Limits.Requests, "max-requests", 0, "request limit")
		fs.Int64Var(&p.Limits.Tools, "max-tools", -1, "tool limit")
		fs.DurationVar(&active, "max-active-time", 0, "active time budget")
		fs.StringVar(&deadline, "deadline", "", "RFC3339 or relative duration")
	case hostapi.MethodGoalList:
		fs.StringVar(&g.afterID, "after", "", "last Goal ID")
		fs.IntVar(&g.limit, "limit", 50, "page size (1-100)")
	case hostapi.MethodGoalAttempts, hostapi.MethodGoalEvidence, hostapi.MethodGoalDecisions:
		fs.Int64Var(&g.afterFence, "after", 0, "last attempt fence")
		fs.IntVar(&g.limit, "limit", 50, "page size (1-100)")
	case hostapi.MethodGoalEffectResolve:
		fs.StringVar(&g.attemptID, "attempt", "", "attempt ID")
		fs.StringVar(&g.executionID, "execution", "", "execution ID")
		fs.StringVar(&g.resolution, "resolution", "", "owner resolution")
	case hostapi.MethodSessionContinuousSet:
		fs.StringVar(&g.enabled, "enabled", "", "true or false")
	}
	if fs.Parse(args) != nil {
		return nil, usage
	}
	if method.Name != hostapi.MethodGoalCreate && method.Name != hostapi.MethodGoalList {
		g.goalID = fs.Arg(0)
		if !hostapi.ValidGoalID(g.goalID) || fs.Parse(fs.Args()[1:]) != nil {
			return nil, usage
		}
	}
	if fs.NArg() != 0 || !g.validFlags(fs) || !hostapi.ValidGoalID(g.botID) || cas && g.revision <= 0 {
		return nil, usage
	}
	switch method.Name {
	case hostapi.MethodGoalCreate, hostapi.MethodGoalBudgetUpdate:
		if active%time.Millisecond != 0 {
			return nil, usage
		}
		p.Limits.ActiveMS = active.Milliseconds()
		ms, err := g.deadlineMS(deadline)
		if err != nil {
			return nil, err
		}
		p.Limits.DeadlineMS = ms
		if !p.Limits.Valid() {
			return nil, usage
		}
	case hostapi.MethodGoalList, hostapi.MethodGoalAttempts, hostapi.MethodGoalEvidence, hostapi.MethodGoalDecisions:
		if g.limit < 1 || g.limit > 100 || g.afterFence < 0 || g.afterID != "" && !hostapi.ValidGoalID(g.afterID) {
			return nil, usage
		}
	case hostapi.MethodGoalEffectResolve:
		if !hostapi.ValidGoalID(g.attemptID) || !hostapi.ValidGoalID(g.executionID) ||
			g.resolution != "applied" && g.resolution != "not_applied" && g.resolution != "abandon" {
			return nil, usage
		}
	case hostapi.MethodSessionContinuousSet:
		if g.enabled != "true" && g.enabled != "false" {
			return nil, usage
		}
	}
	if method.Name == hostapi.MethodGoalCreate {
		p.BotID = g.botID
		if acceptance == "" {
			return nil, usage
		}
		if err := readGoalAcceptance(acceptance, &p.Acceptance); err != nil {
			return nil, err
		}
		if !p.Valid() {
			return nil, usage
		}
	}
	return g, nil
}

// Preserve the time origin, not the computed deadline: an identical retry
// must replay, but changing the requested duration must still conflict.
func (g *goalInvocation) deadlineMS(raw string) (int64, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		if t.Nanosecond()%int(time.Millisecond) != 0 {
			return 0, errors.New("--deadline must be specified in whole milliseconds")
		}
		return t.UnixMilli(), nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 || d%time.Millisecond != 0 {
		return 0, errors.New("--deadline requires RFC3339 or a positive duration in whole milliseconds")
	}
	if g.commandNamespace == "" {
		g.commandID = fmt.Sprintf("goal-%d-%s", time.Now().UnixMilli(), g.commandID)
	}
	tag, rest, _ := strings.Cut(g.commandID, "-")
	stamp, nonce, _ := strings.Cut(rest, "-")
	origin, err := strconv.ParseInt(stamp, 10, 64)
	if tag != "goal" || err != nil || origin <= 0 || origin > math.MaxInt64-d.Milliseconds() || nonce == "" {
		return 0, errors.New("relative --deadline requires the original CLI-generated command ID; use RFC3339 for custom IDs")
	}
	return origin + d.Milliseconds(), nil
}

func readGoalAcceptance(path string, a *hostapi.GoalAcceptance) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.New("cannot open --acceptance file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, hostapi.MaxRequestBytes+1))
	if err != nil || host.DecodeStrict(data, a) != nil {
		return errors.New("--acceptance must be a valid Goal acceptance JSON object")
	}
	return nil
}

func (g *goalInvocation) invoke(ctx context.Context, c *hostclient.Client) (any, error) {
	ref := hostapi.IPCCommandMeta{CommandNamespace: g.commandNamespace, CommandID: g.commandID}
	get := hostapi.GoalGetRequest{BotID: g.botID, GoalID: g.goalID}
	control := hostapi.GoalControlRequest{BotID: g.botID, GoalID: g.goalID, Revision: g.revision}
	history := hostapi.GoalHistoryRequest{BotID: g.botID, GoalID: g.goalID, After: g.afterFence, Limit: g.limit}
	switch g.method.Name {
	case hostapi.MethodGoalCreate:
		return botResult(c.GoalCreate(ctx, ref, g.create))
	case hostapi.MethodGoalAuthorize:
		return botResult(c.GoalAuthorize(ctx, ref, control))
	case hostapi.MethodGoalPause:
		return botResult(c.GoalPause(ctx, ref, control))
	case hostapi.MethodGoalResume:
		return botResult(c.GoalResume(ctx, ref, control))
	case hostapi.MethodGoalCancel:
		return botResult(c.GoalCancel(ctx, ref, control))
	case hostapi.MethodGoalGet:
		return c.GoalGet(ctx, get)
	case hostapi.MethodGoalList:
		return c.GoalList(ctx, hostapi.GoalListRequest{BotID: g.botID, After: g.afterID, Limit: g.limit})
	case hostapi.MethodGoalAttempts:
		return c.GoalAttempts(ctx, history)
	case hostapi.MethodGoalEvidence:
		return c.GoalEvidence(ctx, history)
	case hostapi.MethodGoalDecisions:
		return c.GoalDecisions(ctx, history)
	case hostapi.MethodGoalBudgetGet:
		return c.GoalBudgetGet(ctx, get)
	case hostapi.MethodGoalBudgetUpdate:
		return botResult(c.GoalBudgetUpdate(ctx, ref, hostapi.GoalBudgetUpdateRequest{BotID: g.botID, GoalID: g.goalID, Revision: g.revision, Limits: g.create.Limits}))
	case hostapi.MethodGoalEffects:
		return c.GoalEffects(ctx, get)
	case hostapi.MethodGoalEffectInspect:
		return botResult(c.GoalEffectInspect(ctx, ref, control))
	case hostapi.MethodGoalEffectResolve:
		return botResult(c.GoalEffectResolve(ctx, ref, hostapi.GoalEffectResolveRequest{
			BotID: g.botID, GoalID: g.goalID, Revision: g.revision,
			AttemptID: g.attemptID, ExecutionID: g.executionID, Resolution: g.resolution,
		}))
	case hostapi.MethodSessionContinuousGet:
		return c.SessionContinuousGet(ctx, get)
	case hostapi.MethodSessionContinuousSet:
		return botResult(c.SessionContinuousSet(ctx, ref, hostapi.GoalPolicyRequest{BotID: g.botID, GoalID: g.goalID, Revision: g.revision, Enabled: g.enabled == "true"}))
	default:
		return nil, errors.New(goalUsage)
	}
}

package acp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/mcp"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

func (s *server) prompt(parent context.Context, id json.RawMessage, b *binding, blocks []json.RawMessage) *rpcError {
	input, err := parsePrompt(blocks)
	if err != nil {
		return invalid(err.Error())
	}
	var cmd, arg string
	if len(blocks) == 1 && len(input.images) == 0 {
		cmd, arg = command(input.text)
	} else if name, _ := slashParts(input.text); name == "space" {
		return invalid("Use /space as a standalone text command")
	}
	// A control frame has its own reply, never a turn or cancel handle. Keep
	// the dispatch order even while the current run waits on a provider.
	if cmd == "space" {
		if problem := s.spaceCommand(parent, b, arg); problem != nil {
			return problem
		}
		s.reply(id, promptResponse{StopReason: "end_turn"}, nil)
		return nil
	}
	if b.busy() {
		return busy
	}
	if b.selection.model == "" && !localCommand(cmd) {
		return configurationError
	}
	ctx, cancel := context.WithCancel(parent)
	t := &turn{cancel: cancel, done: make(chan struct{})}
	// Publish the cancel handle before dispatching another frame. Settings
	// and rebinds are serialized by the dispatcher and rejected while active.
	b.mu.Lock()
	b.active = t
	b.mu.Unlock()
	go func() {
		defer cancel()
		response, problem := s.run(ctx, b, input, cmd, arg, t.done)
		s.finishTurn(parent, ctx, b, id, response, problem)
	}()
	return nil
}

func (s *server) finishTurn(parent, ctx context.Context, b *binding, id json.RawMessage, response promptResponse, problem *rpcError) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		response.StopReason, problem = "cancelled", nil
	}
	s.reply(id, response, problem)
	t := b.active
	b.active = nil
	close(t.done)
	if !b.detached && t.pendingTitle != nil {
		// The title belongs to a previous turn, not the cancelled prompt.
		s.notifySessionInfo(parent, t.pendingTitle, b, true)
	}
}

func (s *server) titleChanged(ctx context.Context, e *lcx.Engine, b *binding) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.detached {
		return
	}
	if b.active != nil {
		b.active.pendingTitle = e
		return
	}
	s.notifySessionInfo(ctx, e, b, true)
}

func localCommand(cmd string) bool {
	return cmd == "fast" || cmd == "debug" || cmd == "compact"
}

func (s *server) run(ctx context.Context, b *binding, input promptInput, cmd, arg string, replied <-chan struct{}) (promptResponse, *rpcError) {
	var response promptResponse
	if localCommand(cmd) {
		response.StopReason = "end_turn"
		return response, s.localCommand(ctx, b, cmd, arg)
	}
	review := cmd == "review"
	if review && arg != "" {
		return response, invalid("Usage: /review")
	}
	c := b.selection
	cfg, eff := s.commandConfig(ctx, b)
	if cfg == nil {
		return response, configurationError
	}
	if len(input.images) > 0 && !c.acceptsImages(cfg, eff, b.agentID) {
		return response, invalid(agent.ErrImageUnsupported.Error())
	}
	e, problem := b.ws.open(ctx, s.factory)
	if problem != nil {
		return response, problem
	}
	if c.mode == config.PolicyFull && lcx.ConfiguredDebugGrant(eff, true).Enabled && config.Enabled(b.debug, eff.Features.DAP != "on-demand") {
		if err := e.PrepareDebug(ctx, eff); err != nil {
			return response, failed("Cannot prepare debugger")
		}
	}
	if !review && len(b.servers) != 0 {
		approved := s.approvedServers(ctx, b, e)
		if ctx.Err() != nil {
			response.StopReason = "cancelled"
			return response, nil
		}
		if len(approved) > 0 {
			var registry *mcp.Registry
			var err error
			ctx, registry, err = mcp.WithClientServers(ctx, b.ws.cwd, b.id, approved)
			if err != nil {
				return response, failed("Cannot prepare client MCP servers")
			}
			defer registry.Close()
		}
	}
	original := input.text
	if review {
		var problem *rpcError
		input.text, problem = reviewInput(ctx, e, b)
		if problem != nil {
			return response, problem
		}
	} else {
		input.text = b.expandSkill(original)
	}
	if b.draft != nil {
		opts := *b.draft
		opts.Goal, opts.Input, opts.Images = cmp.Or(title(original), "Image attachment"), input.text, input.images
		if review {
			opts.Goal = "Review uncommitted changes"
		}
		if _, err := e.NewSession(ctx, opts); err != nil {
			return response, failed("Cannot create session")
		}
		// Publish the transition only after the draft preference is queued so
		// a concurrent /space can never be overwritten by the older choice.
		b.mu.Lock()
		b.draft = nil
		var spaceErr error
		if b.draftSpace != 0 {
			// The session now exists. Cancelling the model turn must not lose
			// an independently acknowledged draft setting.
			_, spaceErr = e.SetContextSpace(context.WithoutCancel(ctx), b.id, b.draftSpace)
			b.draftSpace = 0
		}
		b.mu.Unlock()
		s.watchLeaseHints(e, b)
		if spaceErr != nil {
			return response, failed("Cannot queue the draft context limit")
		}
		input = promptInput{} // NewSession already committed the first user row.
	}
	if err := b.applyDebug(ctx, e, eff); err != nil {
		return response, failed("Cannot apply debug grant")
	}
	subagents := config.Enabled(eff.Features.Subagents, true)
	feed := newLiveFeed(ctx, eff.Features)
	opts := lcx.AgentOptions{
		Interactive: true, Input: input.text, Images: input.images, Policy: c.mode,
		ModelRef: c.model, ManualModel: c.manual, Effort: c.override, ServiceTier: c.tierOverride,
		Subagents: &subagents, OnDelta: feed.send,
		TitleFromGoal: true,
		OnTitle: func(titleCtx context.Context) {
			// Never race the prompt's own summary or send to a replacement binding.
			select {
			case <-replied:
			case <-titleCtx.Done():
				return
			}
			s.titleChanged(titleCtx, e, b)
		},
	}
	if review {
		subagents = false
		opts.Policy = config.PolicyReadOnly
		opts.ToolAllowlist = []string{"read_file", "find_files", "list_dir", "search_text"}
	} else if c.mode == config.PolicyWorkspace {
		opts.ApproveExec = s.executionApproval(b, e)
	}
	if enabled := eff.Features.Cognition; enabled != nil {
		opts.Cognition = lcx.CognitionDisabled
		if *enabled {
			if err := e.EnableCognition(ctx); err != nil {
				return response, failed("Cannot enable workspace cognition")
			}
			opts.Cognition = lcx.CognitionEnabled
		}
	}
	priorCost := b.meter.cost
	result, err := e.RunAgentObserved(ctx, b.id, opts, func(readCtx context.Context, after int64, events <-chan lcx.Event) error {
		p := newProjection(readCtx, e, b.id, b.ws.cwd, func(u map[string]any) {
			// Keep the bounded terminal tool receipt on cancellation, but never
			// strand a provider behind an unread stream or approval frame.
			outCtx := ctx
			if u["sessionUpdate"] == "tool_call_update" && u["status"] != "in_progress" {
				outCtx = readCtx
			}
			s.updateContext(outCtx, b.id, u)
		})
		defer close(feed.stopped)
		p.seq, p.feed = after, feed
		return p.stream(readCtx, events, b)
	})
	response.Usage = b.meter.finish(result, priorCost)
	switch {
	case ctx.Err() != nil || errors.Is(err, context.Canceled) || result.ExitKind == agent.KindCancelled:
		response.StopReason = "cancelled"
	case err == nil && result.Status == agent.StatusCompleted:
		response.StopReason = "end_turn"
	case result.ExitKind == agent.KindOutputLimit:
		response.StopReason = "max_tokens"
	case result.ExitKind == agent.KindMaxSteps || result.ExitKind == agent.KindBudgetModelRequests:
		response.StopReason = "max_turn_requests"
	case errors.Is(err, agent.ErrImageUnsupported):
		return response, invalid(agent.ErrImageUnsupported.Error())
	case errors.Is(err, lcx.ErrCognitionPostureConflict):
		return response, failed("Persistent cognition is already enabled; features.cognition=false cannot disable it")
	case errors.Is(err, lcx.ErrRunHeld):
		return response, busy
	default:
		return response, turnFailure(result.ExitKind, err)
	}
	if response.StopReason != "cancelled" {
		s.notifySessionInfo(ctx, e, b, false)
	}
	return response, nil
}

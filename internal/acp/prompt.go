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
	if b.busy() {
		return busy
	}
	input, err := parsePrompt(blocks)
	if err != nil {
		return invalid(err.Error())
	}
	var cmd, arg string
	if len(blocks) == 1 && len(input.images) == 0 {
		cmd, arg = command(input.text)
	}
	if b.selection.model == "" && cmd != "source" && cmd != "debug" {
		return invalid("No tool-capable model is configured for this workspace")
	}
	if len(input.images) > 0 && !b.selection.imageFallback && !b.selection.lookup(b.selection.model).image {
		return invalid(agent.ErrImageUnsupported.Error())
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
		stop, problem := s.run(ctx, b, input, cmd, arg)
		b.mu.Lock()
		if ctx.Err() != nil {
			stop, problem = "cancelled", nil
		}
		s.reply(id, map[string]string{"stopReason": stop}, problem)
		b.active = nil
		close(t.done)
		b.mu.Unlock()
	}()
	return nil
}

func (s *server) run(ctx context.Context, b *binding, input promptInput, cmd, arg string) (string, *rpcError) {
	if cmd == "source" || cmd == "debug" {
		return "end_turn", s.localCommand(ctx, b, cmd, arg)
	}
	review := cmd == "review"
	if review && arg != "" {
		return "", invalid("Usage: /review")
	}
	if !review && len(b.servers) != 0 {
		approved := s.approvedServers(ctx, b)
		if ctx.Err() != nil {
			return "cancelled", nil
		}
		var registry *mcp.Registry
		var err error
		ctx, registry, err = mcp.WithClientServers(ctx, b.ws.cwd, b.id, approved)
		if err != nil {
			return "", failed("Cannot prepare client MCP servers")
		}
		defer registry.Close()
	}
	e, problem := b.ws.open(ctx, s.factory)
	if problem != nil {
		return "", problem
	}
	if review {
		var problem *rpcError
		input.text, problem = reviewInput(ctx, e, b)
		if problem != nil {
			return "", problem
		}
	}
	if b.draft != nil {
		opts := *b.draft
		opts.Goal, opts.Input, opts.Images = cmp.Or(title(input.text), "Image attachment"), input.text, input.images
		if _, err := e.NewSession(ctx, opts); err != nil {
			return "", failed("Cannot create session")
		}
		b.draft = nil
		input = promptInput{} // NewSession already committed the first user row.
	}
	cfg, loadErr := config.LoadSource(b.ws.cwd, b.selection.source)
	if loadErr != nil {
		return "", failed("Cannot resolve the workspace source profile")
	}
	eff := cfg.Effective()
	if err := b.applyDebug(ctx, e, eff); err != nil {
		return "", failed("Cannot apply debug grant")
	}
	c := b.selection
	subagents := config.Enabled(eff.Features.Subagents, true)
	feed := newLiveFeed(ctx, eff.Features)
	opts := lcx.AgentOptions{Interactive: true, Input: input.text, Images: input.images, ModelRef: c.model, Effort: c.override, Policy: c.mode, Subagents: &subagents, Source: c.source, OnDelta: feed.send}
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
				return "", failed("Cannot enable workspace cognition")
			}
			opts.Cognition = lcx.CognitionEnabled
		}
	}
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
		return p.stream(readCtx, events, c.contextSize)
	})
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return "cancelled", nil
	}
	if err == nil && result.Status == agent.StatusCompleted {
		return "end_turn", nil
	}
	switch result.ExitKind {
	case agent.KindCancelled:
		return "cancelled", nil
	case agent.KindOutputLimit:
		return "max_tokens", nil
	case agent.KindMaxSteps, agent.KindBudgetModelRequests:
		return "max_turn_requests", nil
	}
	if errors.Is(err, agent.ErrImageUnsupported) {
		return "", invalid(agent.ErrImageUnsupported.Error())
	}
	if errors.Is(err, lcx.ErrCognitionPostureConflict) {
		return "", failed("Persistent cognition is already enabled; features.cognition=false cannot disable it")
	}
	if errors.Is(err, lcx.ErrRunHeld) {
		return "", busy
	}
	// Provider errors can include raw upstream payloads, including reasoning.
	return "", failed("Agent turn failed; check the configured model, credentials and session state")
}

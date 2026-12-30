package acp

import (
	"context"
	"reflect"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

// External agents are independent executors. Never expand native slash skills,
// start client MCP servers, prepare DAP or forward LCX policy and model flags.
func (s *server) runHarness(ctx context.Context, b *binding, input promptInput) (promptResponse, *rpcError) {
	var response promptResponse
	if len(input.images) != 0 {
		return response, invalid(agent.ErrImageUnsupported.Error())
	}
	cfg, err := config.Load(b.ws.cwd)
	if err != nil {
		s.refreshPicker(ctx, b, nil)
		return response, configurationError
	}
	eff := cfg.Effective()
	if !eff.ExposesHarnesses() {
		s.refreshPicker(ctx, b, nil)
		return response, harnessUnavailable
	}
	s.refreshPicker(ctx, b, harnessPickers(lcx.CachedHarnessCatalog(eff)))
	settings, ok := b.selection.harnessSettings()
	if !ok {
		return response, harnessUnavailable
	}
	e, problem := b.ws.open(ctx, s.factory)
	if problem != nil {
		return response, problem
	}
	if b.draft != nil {
		if problem := s.commitDraft(ctx, e, b, title(input.text), input); problem != nil {
			return response, problem
		}
		input = promptInput{}
	}
	// The first durable commit and its lock notification can block. Recheck
	// the ACP-specific opt-out at launch, independently of Core's trust gate.
	if !harnessEnabled(b) {
		s.refreshPicker(ctx, b, nil)
		return response, harnessUnavailable
	}
	r := &b.selection.external
	response, problem = s.runObserved(ctx, e, b, lcx.AgentOptions{
		Interactive: true, Input: input.text, Harness: r.id, HarnessSettings: settings,
	}, eff.Features)
	if ctx.Err() != nil || problem != nil || response.StopReason != "end_turn" {
		return response, problem
	}
	// The live model can change its menus while applying a setter. Use only
	// this session's confirmed settings, intersected with the public snapshot.
	state, err := e.HarnessState(ctx, b.id)
	if err != nil || state.Harness != r.id {
		return response, harnessUnavailable
	}
	before, previous := b.selection.harnessValues(), b.selection.peers
	r.saved = state.Settings
	r.model, r.mode, r.thought = lcx.HarnessSetting{}, lcx.HarnessSetting{}, lcx.HarnessSetting{}
	b.selection.replacePeers(workspacePickers(b.ws.cwd))
	if before != b.selection.harnessValues() || !reflect.DeepEqual(previous, b.selection.peers) {
		s.notifyOptions(ctx, b)
	}
	return response, nil
}

func (c selection) harnessValues() (values [3]string) {
	if p := c.peer(c.external.id); p != nil {
		for i, o := range [...]*lcx.HarnessOption{p.model, p.mode, p.thought} {
			if o != nil {
				values[i] = c.external.current(o)
			}
		}
	}
	return values
}

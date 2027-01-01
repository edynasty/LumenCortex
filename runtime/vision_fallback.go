package runtime

import (
	"context"
	"slices"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/internal/session"
	"github.com/edynasty/LumenCortex/protocol"
)

// An explicit trusted role is the opt-in. Never resolve a workspace alias
// independently of AuxiliaryCandidates or open a provider for a direct send.
func (e *Engine) visionRoute(cfg *config.Config, models map[config.ModelRef]agent.Model) func() (agent.Model, error) {
	for _, m := range models {
		if slices.Contains(m.InputModalities, "image") {
			return nil
		}
	}
	for _, candidate := range cfg.AuxiliaryCandidates("@vision") {
		m, err := cfg.Resolve(candidate.Model)
		if err != nil || !slices.Contains(m.InputModalities, "image") {
			continue
		}
		if m.Profile != nil && hasModelLimit(runBudget(m.Profile, nil, nil)) {
			return nil
		}
		return func() (agent.Model, error) {
			client, err := e.providerFactory(m)
			if err != nil {
				return agent.Model{}, agent.ErrImageUnsupported
			}
			return agent.Model{Ref: m.Ref, Context: m.Context, Output: m.Output, ProviderPkg: m.Package, Client: client, Price: m.Cost, InputModalities: m.InputModalities}, nil
		}
	}
	return nil
}
func (s agentStore) VisionCaption(ctx context.Context, p session.AttachmentProof) (string, string, error) {
	return s.store.VisionCaption(ctx, p)
}
func (s agentStore) VisionTools(ctx context.Context, id string, from int64) (map[int64][]session.AttachmentProof, error) {
	if id != s.owner.SessionID {
		return nil, session.ErrRunAdmission
	}
	return s.store.VisionTools(ctx, id, from)
}
func (s agentStore) SettleVisionCaption(ctx context.Context, id string, p session.AttachmentProof, text string, usage protocol.Usage) (string, error) {
	return s.store.SettleVisionCaption(ctx, s.owner, id, p, text, usage)
}

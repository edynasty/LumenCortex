package acp

import (
	"errors"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/internal/agent"
	"github.com/edynasty/LumenCortex/protocol"
	lcx "github.com/edynasty/LumenCortex/runtime"
)

var configurationError = &rpcError{-32004, "Invalid LumenCortex configuration; check the role, tool-capable model, reasoning and service tier settings"}

// Match typed causes through recovery and run wrappers. Never forward upstream
// text, diagnostic fields, credential references, request bodies or URLs.
func turnFailure(kind string, err error) *rpcError {
	var upstream *protocol.ProviderError
	errors.As(err, &upstream)
	switch {
	case errors.Is(err, config.ErrCredentialNotFound):
		return &rpcError{-32000, "Authentication required: configured provider credential is missing"}
	case kind == agent.KindProviderAuth || upstream != nil && upstream.Class == protocol.ClassAuth:
		return &rpcError{-32000, "Authentication required: provider rejected the configured credential"}
	case kind == agent.KindWindowOverflow || kind == agent.KindProviderCapacity || upstream != nil && upstream.Class == protocol.ClassCapacity:
		return &rpcError{-32013, "Context limit exceeded; use /compact, shorten the prompt or select a model with a larger context window"}
	case kind == agent.KindConfig || errors.Is(err, config.ErrInvalidConfig) || errors.Is(err, lcx.ErrUnknownModel) ||
		errors.Is(err, lcx.ErrUnknownAgent) || errors.Is(err, lcx.ErrInvalidEffort) || errors.Is(err, lcx.ErrModelWithoutToolCalling):
		return configurationError
	case upstream != nil && upstream.Status == 429:
		return &rpcError{-32029, "Provider rate limit reached (HTTP 429); retry later"}
	case upstream != nil && upstream.Status == 503:
		return &rpcError{-32053, "Provider unavailable (HTTP 503); retry later or choose a different model"}
	case upstream != nil && upstream.Reason == protocol.ReasonRateLimited:
		return &rpcError{-32029, "Provider rate limit reached; retry later"}
	case kind == agent.KindProviderAvailability || upstream != nil && upstream.Class == protocol.ClassAvailability:
		return &rpcError{-32053, "Provider unavailable; retry later or choose a different model"}
	case kind == agent.KindProviderBadRequest || upstream != nil && upstream.Class == protocol.ClassBadRequest:
		return &rpcError{-32040, "Provider rejected the request; check the model and request settings"}
	default:
		return failed("Agent turn failed; check the session state")
	}
}

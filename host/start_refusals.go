package host

import (
	"errors"

	"github.com/edynasty/LumenCortex/config"
	"github.com/edynasty/LumenCortex/hostapi"
	"github.com/edynasty/LumenCortex/runtime"
)

// Only refine a matching, already-sanitized code. An authorization, cancellation or
// reconciliation error takes precedence even if it wraps a configuration error.
func startRefusalReason(err error, code hostapi.Code) hostapi.StartRefusalReason {
	switch code {
	case hostapi.CodeInvalidArgument:
		switch {
		case errors.Is(err, runtime.ErrInvalidEffort):
			return hostapi.StartInvalidEffort
		case errors.Is(err, runtime.ErrUnknownModel):
			if !errors.Is(err, config.ErrInvalidConfig) {
				return hostapi.StartUnknownModel
			}
			return hostapi.StartInvalidConfig
		case errors.Is(err, runtime.ErrModelWithoutToolCalling):
			return hostapi.StartModelWithoutTools
		case errors.Is(err, runtime.ErrUnknownAgent):
			return hostapi.StartUnknownAgent
		case errors.Is(err, runtime.ErrAgentNotForConversation), errors.Is(err, runtime.ErrAgentUseMismatch):
			return hostapi.StartAgentIneligible
		}
	case hostapi.CodeNotSupported:
		if errors.Is(err, runtime.ErrHostIntentUnsupported) {
			return hostapi.StartIntentUnsupported
		}
	case hostapi.CodePreconditionFailed:
		if errors.Is(err, runtime.ErrToolPolicySourceChanged) {
			return hostapi.StartPolicyChanged
		}
	case hostapi.CodeInternal:
		switch {
		case errors.Is(err, config.ErrSubagentModelRetired):
			return hostapi.StartRetiredConfig
		case errors.Is(err, config.ErrCredentialNotFound):
			return hostapi.StartCredentialMissing
		case errors.Is(err, config.ErrInvalidConfig), errors.Is(err, config.ErrCredentialRedirect):
			return hostapi.StartInvalidConfig
		}
	}
	return ""
}

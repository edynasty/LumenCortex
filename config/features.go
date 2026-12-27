package config

import "cmp"

// Features records explicit settings. A nil flag inherits the host's default;
// notably the default for subagents depends on the kind of session.
type Features struct {
	LSP             *bool        `json:"lsp,omitempty"`
	DAP             string       `json:"dap,omitempty"`
	MCPDirect       *bool        `json:"mcpDirect,omitempty"`
	Subagents       *bool        `json:"subagents,omitempty"`
	Cognition       *bool        `json:"cognition,omitempty"`
	Notebooks       NotebookMode `json:"notebooks,omitempty"`
	WorkUnits       *bool        `json:"workUnits,omitempty"`
	BashPipeProbe   *bool        `json:"bashPipeProbe,omitempty"`
	ReasoningStream *bool        `json:"reasoningStream,omitempty"`
	MoveLight       *bool        `json:"moveLight,omitempty"`
	FirstExitAudit  *bool        `json:"firstExitAudit,omitempty"`
}

// Enabled resolves an optional feature flag without conflating false with absent.
func Enabled(flag *bool, fallback bool) bool {
	if flag == nil {
		return fallback
	}
	return *flag
}

func (f Features) over(o *Features) Features {
	if o == nil {
		return f
	}
	return Features{
		LSP: cmp.Or(o.LSP, f.LSP), DAP: cmp.Or(o.DAP, f.DAP),
		MCPDirect: cmp.Or(o.MCPDirect, f.MCPDirect),
		Subagents: cmp.Or(o.Subagents, f.Subagents), Cognition: cmp.Or(o.Cognition, f.Cognition),
		Notebooks: cmp.Or(o.Notebooks, f.Notebooks), WorkUnits: cmp.Or(o.WorkUnits, f.WorkUnits),
		BashPipeProbe:   cmp.Or(o.BashPipeProbe, f.BashPipeProbe),
		ReasoningStream: cmp.Or(o.ReasoningStream, f.ReasoningStream),
		MoveLight:       cmp.Or(o.MoveLight, f.MoveLight),
		FirstExitAudit:  cmp.Or(o.FirstExitAudit, f.FirstExitAudit),
	}
}

func cloneFlag(flag *bool) *bool {
	if flag == nil {
		return nil
	}
	v := *flag
	return &v
}

func (f Features) clone() Features {
	f.LSP = cloneFlag(f.LSP)
	f.MCPDirect = cloneFlag(f.MCPDirect)
	f.Subagents = cloneFlag(f.Subagents)
	f.Cognition = cloneFlag(f.Cognition)
	f.WorkUnits = cloneFlag(f.WorkUnits)
	f.BashPipeProbe = cloneFlag(f.BashPipeProbe)
	f.ReasoningStream = cloneFlag(f.ReasoningStream)
	f.MoveLight = cloneFlag(f.MoveLight)
	f.FirstExitAudit = cloneFlag(f.FirstExitAudit)
	return f
}

package backend

import lcx "github.com/edynasty/LumenCortex/runtime"

type AgentDebugSnapshot struct {
	RunID    string `json:"runId"`
	State    string `json:"state"`
	Revision uint64 `json:"revision"`
	Boundary struct {
		Event      string `json:"event"`
		Step       int64  `json:"step"`
		Tool       string `json:"tool,omitempty"`
		ToolCallID string `json:"toolCallId,omitempty"`
		Agent      string `json:"agent,omitempty"`
		Failed     bool   `json:"failed,omitempty"`
		Denied     bool   `json:"denied,omitempty"`
	} `json:"boundary"`
	Breakpoints        []lcx.AgentDebugBreakpoint `json:"breakpoints"`
	Reason             string                     `json:"reason,omitempty"`
	BreakpointsUnknown bool                       `json:"breakpointsUnknown,omitempty"`
}
type AgentDebugCommand = lcx.AgentDebugCommand

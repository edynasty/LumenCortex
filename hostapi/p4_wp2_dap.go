package hostapi

type DebugDAPHostRequest struct {
	Scope        *Scope `json:"scope,omitempty"`
	AttachmentID string `json:"attachmentId,omitempty"`
}

type DebugDAPDiscoverySetRequest struct {
	Discover         bool   `json:"discover"`
	ExpectedRevision string `json:"expectedRevision"`
}

type DebugDAPGrantSetRequest struct {
	Scope         Scope  `json:"scope"`
	AttachmentID  string `json:"attachmentId"`
	Enabled       bool   `json:"enabled"`
	AllowAttach   bool   `json:"allowAttach"`
	AllowEvaluate bool   `json:"allowEvaluate"`
}

type DebugDAPStateRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
}

type DebugDAPStartRequest struct {
	Scope            Scope    `json:"scope"`
	AttachmentID     string   `json:"attachmentId"`
	AdapterID        string   `json:"adapterId"`
	Program          string   `json:"program"`
	Args             []string `json:"args,omitempty"`
	PrepareForAttach bool     `json:"prepareForAttach,omitempty"`
	RunID            string   `json:"runId,omitempty"`
}

type DebugDAPControlAndWaitRequest struct {
	Scope             Scope       `json:"scope"`
	AttachmentID      string      `json:"attachmentId"`
	Target            DebugDAPRef `json:"target"`
	Action            string      `json:"action"`
	ThreadID          int         `json:"threadId,omitempty"`
	TimeoutMS         int         `json:"timeoutMs,omitempty"`
	Async             bool        `json:"async,omitempty"`
	TerminateDebuggee *bool       `json:"terminateDebuggee,omitempty"`
}

type DebugDAPStopRequest struct {
	Scope             Scope       `json:"scope"`
	AttachmentID      string      `json:"attachmentId"`
	Target            DebugDAPRef `json:"target"`
	TerminateDebuggee bool        `json:"terminateDebuggee"`
}

type DebugDAPTakeoverRequest struct {
	Scope        Scope       `json:"scope"`
	AttachmentID string      `json:"attachmentId"`
	Target       DebugDAPRef `json:"target"`
	Owner        string      `json:"owner"`
}

type DebugDAPSetBreakpointsRequest struct {
	Scope        Scope                    `json:"scope"`
	AttachmentID string                   `json:"attachmentId"`
	Target       DebugDAPRef              `json:"target"`
	Path         string                   `json:"path"`
	Breakpoints  []DebugDAPBreakpointSpec `json:"breakpoints"`
}

type DebugDAPSetExceptionBreakpointsRequest struct {
	Scope        Scope       `json:"scope"`
	AttachmentID string      `json:"attachmentId"`
	Target       DebugDAPRef `json:"target"`
	Filters      []string    `json:"filters"`
}

type DebugDAPInspectRequest struct {
	Scope        Scope       `json:"scope"`
	AttachmentID string      `json:"attachmentId"`
	Target       DebugDAPRef `json:"target"`
	StopEpoch    string      `json:"stopEpoch"`
	Kind         string      `json:"kind"`
	Reference    int         `json:"reference,omitempty"`
	Start        int         `json:"start,omitempty"`
	Count        int         `json:"count,omitempty"`
}

type DebugDAPEvaluateRequest struct {
	Scope        Scope       `json:"scope"`
	AttachmentID string      `json:"attachmentId"`
	Target       DebugDAPRef `json:"target"`
	StopEpoch    string      `json:"stopEpoch"`
	FrameID      int         `json:"frameId"`
	Expression   string      `json:"expression"`
	SideEffects  bool        `json:"sideEffects"`
}

type DebugDAPOutputRequest struct {
	Scope        Scope       `json:"scope"`
	AttachmentID string      `json:"attachmentId"`
	Target       DebugDAPRef `json:"target"`
	Offset       string      `json:"offset"`
}

type DebugDAPRef struct {
	ServerInstanceID string `json:"serverInstanceId"`
	DebugID          string `json:"debugId"`
	ControlEpoch     string `json:"controlEpoch"`
}

type DebugDAPAdapterView struct {
	ID        string `json:"id"`
	Language  string `json:"language"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Preset    bool   `json:"preset"`
}

type DebugDAPHostView struct {
	Environment        bool                  `json:"environment"`
	DiscoverPreference bool                  `json:"discoverPreference"`
	Revision           string                `json:"revision"`
	EffectiveSource    string                `json:"effectiveSource"`
	DiscoveryFailed    bool                  `json:"discoveryFailed"`
	Adapters           []DebugDAPAdapterView `json:"adapters"`
}

type DebugDAPDiscoveryResult struct {
	Discover            bool   `json:"discover"`
	Revision            string `json:"revision"`
	EffectiveOnNextOpen bool   `json:"effectiveOnNextOpen"`
}

type DebugDAPGrantView struct {
	Enabled       bool `json:"enabled"`
	AllowAttach   bool `json:"allowAttach"`
	AllowEvaluate bool `json:"allowEvaluate"`
}

type DebugDAPStateView struct {
	Adapters []DebugDAPAdapterView `json:"adapters"`
	Grant    DebugDAPGrantView     `json:"grant"`
	Sessions []DebugDAPSessionView `json:"sessions"`
}

type DebugDAPSessionView struct {
	Target           DebugDAPRef `json:"target"`
	RunID            string      `json:"runId,omitempty"`
	AdapterID        string      `json:"adapterId"`
	State            string      `json:"state"`
	Owner            string      `json:"owner"`
	ThreadID         int         `json:"threadId,omitempty"`
	StopEpoch        string      `json:"stopEpoch"`
	StopReason       string      `json:"stopReason,omitempty"`
	ExceptionFilters []string    `json:"exceptionFilters"`
	FirstOffset      string      `json:"firstOffset"`
	NextOffset       string      `json:"nextOffset"`
}

type DebugDAPControlWaitResult struct {
	Session           DebugDAPSessionView `json:"session"`
	Accepted          bool                `json:"accepted"`
	WaitOutcome       string              `json:"waitOutcome"`
	StopReason        string              `json:"stopReason,omitempty"`
	ExceptionID       string              `json:"exceptionId,omitempty"`
	Cleanup           string              `json:"cleanup,omitempty"`
	TerminateDebuggee *bool               `json:"terminateDebuggee,omitempty"`
}

type DebugDAPStopResult struct {
	Session           DebugDAPSessionView `json:"session"`
	TerminateDebuggee bool                `json:"terminateDebuggee"`
	Cleanup           string              `json:"cleanup"`
	AdapterState      string              `json:"adapterState"`
	TargetOutcome     string              `json:"targetOutcome"`
}

type DebugDAPBreakpointSpec struct {
	Line         int    `json:"line"`
	Condition    string `json:"condition,omitempty"`
	HitCondition string `json:"hitCondition,omitempty"`
}

type DebugDAPBreakpointView struct {
	RequestedLine int  `json:"requestedLine"`
	Line          int  `json:"line"`
	Verified      bool `json:"verified"`
}

type DebugDAPBreakpointsResult struct {
	Breakpoints []DebugDAPBreakpointView `json:"breakpoints"`
}

type DebugDAPExceptionBreakpointsResult struct {
	Filters     []string                 `json:"filters"`
	Breakpoints []DebugDAPBreakpointView `json:"breakpoints"`
}

type DebugDAPThread struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type DebugDAPFrame struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Line int    `json:"line"`
	Path string `json:"path,omitempty"`
}

type DebugDAPScope struct {
	Name               string `json:"name"`
	VariablesReference int    `json:"variablesReference"`
}

type DebugDAPVariable struct {
	Name               string `json:"name"`
	Value              string `json:"value"`
	Type               string `json:"type,omitempty"`
	VariablesReference int    `json:"variablesReference"`
}

type DebugDAPInspectView struct {
	StopEpoch   string             `json:"stopEpoch"`
	Threads     []DebugDAPThread   `json:"threads"`
	StackFrames []DebugDAPFrame    `json:"stackFrames"`
	Scopes      []DebugDAPScope    `json:"scopes"`
	Variables   []DebugDAPVariable `json:"variables"`
	Omitted     bool               `json:"omitted"`
	TotalFrames *int               `json:"totalFrames,omitempty"`
}

type DebugDAPEvaluateResult struct {
	StopEpoch          string `json:"stopEpoch"`
	Result             string `json:"result"`
	Type               string `json:"type,omitempty"`
	VariablesReference int    `json:"variablesReference"`
	Omitted            bool   `json:"omitted"`
}

type DebugDAPOutputItem struct {
	Kind            string      `json:"kind"`
	Target          DebugDAPRef `json:"target"`
	Offset          string      `json:"offset"`
	NextOffset      string      `json:"nextOffset"`
	DataBase64      string      `json:"dataBase64,omitempty"`
	OmissionVisible bool        `json:"omissionVisible"`
	State           string      `json:"state,omitempty"`
}

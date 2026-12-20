package hostapi

import "time"

// HubTaskSpec seeds a work unit; assignment, status and verification are runtime-owned.
type HubTaskSpec struct {
	ID        string   `json:"id"`
	Goal      string   `json:"goal"`
	DependsOn []string `json:"dependsOn,omitempty"`
	Agent     string   `json:"agent,omitempty"`
}

type HubConfigureRequest struct {
	Scope        Scope         `json:"scope"`
	AttachmentID string        `json:"attachmentId"`
	Specs        []HubTaskSpec `json:"specs"`
}

type HubConfigureView struct {
	Configured bool `json:"configured"`
}

// HubTaskLeaseRef identifies the exact live claim to transfer, including both CAS timestamps.
type HubTaskLeaseRef struct {
	RootID    string    `json:"rootId"`
	UnitID    string    `json:"unitId"`
	Holder    string    `json:"holder,omitempty"`
	LeaseID   string    `json:"leaseId"`
	ExpiresAt time.Time `json:"expiresAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type HubControlArgs struct {
	Input    string            `json:"input,omitempty"`
	Agent    string            `json:"agent,omitempty"`
	Policy   Policy            `json:"policy,omitempty"`
	MaxSteps int               `json:"maxSteps,omitempty"`
	Text     string            `json:"text,omitempty"`
	Unit     string            `json:"unit,omitempty"`
	Target   string            `json:"target,omitempty"`
	Note     string            `json:"note,omitempty"`
	Mode     string            `json:"mode,omitempty"`
	Leases   []HubTaskLeaseRef `json:"leases,omitempty"`
}

// The IPC command metadata supplies the only command ID. Revision zero addresses an idle session.
type HubControlRequest struct {
	Scope            Scope           `json:"scope"`
	AttachmentID     string          `json:"attachmentId"`
	Verb             string          `json:"verb"`
	RunID            string          `json:"runId,omitempty"`
	ExpectedRevision uint64          `json:"expectedRevision"`
	Args             *HubControlArgs `json:"args,omitempty"`
}

// HubCommandOutcomeView carries native refusals as outcomes, not transport failures.
type HubCommandOutcomeView struct {
	Status           string      `json:"status"`
	Verb             string      `json:"verb"`
	CommandID        string      `json:"commandId"`
	Code             string      `json:"code,omitempty"`
	Error            string      `json:"error,omitempty"`
	Note             string      `json:"note,omitempty"`
	Target           string      `json:"target,omitempty"`
	Duplicate        bool        `json:"duplicate,omitempty"`
	Agent            WP8HubAgent `json:"agent"`
	ExpectedRevision uint64      `json:"expectedRevision"`
	Revision         uint64      `json:"revision"`
}

type HubMessagesSendRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	Recipient    string `json:"recipient"`
	ID           string `json:"id"`
	Body         string `json:"body"`
}

type HubMessagesSendView struct {
	Message WP8HubMessage `json:"message"`
}

type TaskProposedStartRequest struct {
	Scope        Scope  `json:"scope"`
	AttachmentID string `json:"attachmentId"`
	TaskID       string `json:"taskId"`
}

// ExecutionTaskView identifies the isolated checkout without exposing its physical path.
type ExecutionTaskView struct {
	SessionID       string             `json:"sessionId"`
	ParentSessionID string             `json:"parentSessionId"`
	TaskID          string             `json:"taskId"`
	Base            string             `json:"base"`
	Runtime         SessionRuntimeView `json:"runtime"`
	Status          string             `json:"status"`
}

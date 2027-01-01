// Package dispatch defines the immutable contracts shared by the two ledgers.
// It has no database, transport or engine dependencies.
package dispatch

import "context"

const (
	Native = "lcx"
	OMP    = "omp"
)

// Limits always bound a single execution. Native requires positive request
// capacity; zero tools means no tools. OMP can only accept the explicit
// external fallback with both counters absent (zero).
type Limits struct {
	VerifyMS         int64 `json:"verifyMs,omitempty"`
	Requests         int64 `json:"maxRequests"`
	Tools            int64 `json:"maxTools"`
	WallMS           int64 `json:"maxWallMs"`
	DeadlineMS       int64 `json:"deadlineMs"`
	Files            int64 `json:"maxChangedFiles"`
	Bytes            int64 `json:"maxChangeBytes"`
	PatchBytes       int64 `json:"maxPatchBytes"`
	ExternalFallback bool  `json:"externalFallback"`
}

type Spec struct {
	SpecVersion        int                 `json:"specVersion,omitempty"`
	Candidate          *Candidate          `json:"candidate,omitempty"`
	GoalID             string              `json:"goalId"`
	BindingID          string              `json:"bindingId"`
	Harness            string              `json:"harness"`
	Objective          string              `json:"objective"`
	Paths              []string            `json:"paths"`
	FinalSHA256        string              `json:"finalSha256"`
	Model              string              `json:"model,omitempty"`
	Mode               string              `json:"mode,omitempty"`
	Activation         string              `json:"activation"`
	Limits             Limits              `json:"limits"`
	BaselineAcceptance *BaselineAcceptance `json:"baselineAcceptance,omitempty"`
	Delivery           bool                `json:"delivery,omitempty"`
	DeliveryPolicy     string              `json:"deliveryPolicy,omitempty"`
}

type Order struct {
	Spec
	ID, Digest, State, BotID, GrantID, Issuer, WorkspaceID, Incarnation, EpisodeID, RoutineID, ConfigDigest string
	Revision, GrantRevision, AuthorityRevision, ScopeGeneration                                             int64
}

type Command struct {
	ContractMinor                                                                                     int
	Action, BotID, Actor, OperationID, IntentDigest                                                   string
	OrderID, DispatchID, BindingID, Harness, Digest, InstructionID, Instruction, Reason, ConfigDigest string
	AuthorityRevision, Revision                                                                       int64
	Spec                                                                                              Spec
}

type Receipt struct {
	OrderID, DispatchID, InstructionID, State, Harness, Digest string
	Revision, ControlRevision                                  int64
	BaselineStatus                                             string `json:"baselineStatus,omitempty"`
	NoBusinessAcceptanceCriterion                              bool   `json:"noBusinessAcceptanceCriterion,omitempty"`
}

type Lease struct {
	Home, ID, Owner string
	Fence, UntilMS  int64
}

type RunRef struct {
	WorkspaceID, Incarnation, SessionID, RunID, CheckoutID string
	Epoch                                                  int64
}

type Job struct {
	Lease
	Order                                                Order
	State, Reason, AttemptID, InstructionID, Instruction string
	ControlRevision, StartedMS, DeadlineMS               int64
	Target                                               RunRef
	Evidence                                             *Evidence
}

type Event struct {
	State, Reason  string
	AtMS, Revision int64
}

type Ticket struct {
	Lease
	OrderID, Digest, Harness, State     string
	Target                              RunRef
	DeadlineMS, RequestLimit, ToolLimit int64
}

type Changes struct {
	Files, Bytes, PatchBytes            int64
	Complete, WithinScope, WithinLimits bool
	Baseline, Digest                    string
}

type Evidence struct {
	VerifyMSUsed                                                                               int64                    `json:"verifyMsUsed,omitempty"`
	Certificate                                                                                *VerificationCertificate `json:"certificate,omitempty"`
	AcceptanceCertificate                                                                      *VerificationCertificate `json:"acceptanceCertificate,omitempty"`
	MatchedKeyBitmap                                                                           uint32                   `json:"matchedKeyBitmap,omitempty"`
	ResultID, DispatchID, OrderDigest, Harness, State, Reason, StopReason, FinalSHA256, Digest string
	Target                                                                                     RunRef
	Requests, Tools, WallMS                                                                    int64
	UsageKnown, SettingsConfirmed, CleanupConfirmed, Forced, Verified                          bool
	ExitCode                                                                                   *int
	Changes                                                                                    Changes
}

type Assessment struct {
	Harness, ConfigDigest, Reason, Model, Mode       string
	Registered, Probed, Confirmed, Admissible, Steer bool
	ProbedMS                                         int64
}

type Permission struct {
	ID, Title string
	Target    RunRef
	Options   []string
}

type Hooks struct {
	Guard      func(context.Context, func() error) error
	Started    func(context.Context, RunRef) error
	Permission func(context.Context, Permission) (string, error)
}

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
	SeatID             string              `json:"seatId,omitempty"`
	SeatRevision       int64               `json:"seatRevision,omitempty"`
	CognitionMode      string              `json:"cognitionMode,omitempty"`
	ProfileID          string              `json:"profileId,omitempty"`
	ProfileDigest      string              `json:"profileDigest,omitempty"`
	EnvelopeID         string              `json:"envelopeId,omitempty"`
	WorkUnitID         string              `json:"workUnitId,omitempty"`
	ContractRev        int64               `json:"contractRev,omitempty"`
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

type BatchSlot struct {
	Number   int    `json:"slotNo"`
	OrderID  string `json:"workOrderRef"`
	Revision int64  `json:"expectedOrderRevision"`
	Digest   string `json:"expectedDigest,omitempty"`
}
type BatchMember struct {
	Slot int    `json:"slotNo"`
	ID   string `json:"dispatchId"`
}
type BatchResult struct {
	ID      string        `json:"batchId"`
	State   string        `json:"state"`
	Members []BatchMember `json:"slots"`
}

type Command struct {
	Slots                                                                                             []BatchSlot
	Derivation                                                                                        Derivation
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

type StructuredDrift struct {
	ContractRev int64  `json:"contractRev"`
	WorkUnitID  string `json:"workUnitId"`
	ReasonCode  string `json:"reasonCode"`
	ArtifactSeq int64  `json:"artifactSeq"`
	PathsDigest string `json:"pathsDigest"`
}

type Evidence struct {
	Drift                                                                                      *StructuredDrift         `json:"drift,omitempty"`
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

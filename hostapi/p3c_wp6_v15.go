package hostapi

import "time"

// These are detached wire values, not aliases of runtime or storage records.
// A nullable value is not equivalent to a measured zero. Subject fields are
// deliberately flat: the strict decoder requires each field by its exact name.

type ContextWindowRequest struct {
	Scope Scope `json:"scope"`
}

type ContextWindowView struct {
	Scope             Scope              `json:"scope"`
	CapturedAt        time.Time          `json:"capturedAt"`
	ObservationID     string             `json:"observationId"`
	SampleStatus      string             `json:"sampleStatus"`
	Step              string             `json:"step,omitempty"`
	AnsweredSeq       string             `json:"answeredSeq,omitempty"`
	AnsweredAt        *time.Time         `json:"answeredAt,omitempty"`
	ProjectionMode    string             `json:"projectionMode"`
	ModelContextLimit ContextTokens      `json:"modelContextLimit"`
	LimitSource       string             `json:"limitSource"`
	OutputReserve     ContextTokens      `json:"outputReserve"`
	EffectiveMargin   ContextTokens      `json:"effectiveMargin"`
	UsableLimit       ContextTokens      `json:"usableLimit"`
	Used              ContextTokens      `json:"used"`
	Segments          []ContextSegment   `json:"segments"`
	Occupancy         *float64           `json:"occupancy,omitempty"`
	DroppedGroups     string             `json:"droppedGroups,omitempty"`
	FirstIncludedSeq  string             `json:"firstIncludedSeq,omitempty"`
	WindowStartSeq    string             `json:"windowStartSeq,omitempty"`
	LastReset         *ContextTransition `json:"lastReset"`
	LastCompaction    *ContextTransition `json:"lastCompaction"`
	SampleRelation    string             `json:"sampleRelation"`
}

type ContextTokens struct {
	Quality string `json:"quality"`
	Tokens  *int   `json:"tokens"`
}

type ContextSegment struct {
	Kind    string `json:"kind"`
	Quality string `json:"quality"`
	Tokens  *int   `json:"tokens"`
}

type ContextTransition struct {
	Sequence string     `json:"sequence"`
	At       *time.Time `json:"at,omitempty"`
}

type ContextGraphRequest struct {
	Scope             Scope `json:"scope"`
	IncludeExperience bool  `json:"includeExperience"`
}

type ContextGraphView struct {
	Scope            Scope                       `json:"scope"`
	CapturedAt       time.Time                   `json:"capturedAt"`
	ObservationID    string                      `json:"observationId"`
	StateVersion     string                      `json:"stateVersion"`
	Nodes            []ProjectedContextNode      `json:"nodes"`
	Links            []ContextLink               `json:"links"`
	Attention        []ProjectedContextAttention `json:"attention"`
	ExperienceStatus string                      `json:"experienceStatus"`
	Truncated        bool                        `json:"truncated"`
	PartialReasons   []string                    `json:"partialReasons"`
	PrunedThrough    string                      `json:"prunedThrough"`
	AlertCoverage    string                      `json:"alertCoverage"`
}

type ProjectedContextNode struct {
	ID         string                 `json:"id"`
	Kind       string                 `json:"kind"`
	Source     ProjectedContextSource `json:"source"`
	Status     string                 `json:"status"`
	Validation string                 `json:"validation"`
	Freshness  string                 `json:"freshness"`
	LabelCode  string                 `json:"labelCode"`
}

type ProjectedContextSource struct {
	Kind     string `json:"kind"`
	Ref      string `json:"ref"`
	Revision string `json:"revision,omitempty"`
}

type ContextLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

type ProjectedContextAttention struct {
	NodeID     string `json:"nodeId"`
	Reason     string `json:"reason"`
	Validation string `json:"validation"`
	Freshness  string `json:"freshness"`
}

type VerificationGetRequest struct {
	Scope Scope `json:"scope"`
}

type VerificationView struct {
	Scope        Scope                         `json:"scope"`
	RecordStatus string                        `json:"recordStatus"`
	UpdatedAt    *time.Time                    `json:"updatedAt,omitempty"`
	Freshness    string                        `json:"freshness"`
	Claims       VerificationClaimsObservation `json:"claims"`
	VerifiedNow  *bool                         `json:"verifiedNow"`
}

type VerificationClaimsObservation struct {
	Required  int  `json:"required"`
	Confirmed int  `json:"confirmed"`
	Stale     int  `json:"stale"`
	Unsettled int  `json:"unsettled"`
	Rejected  int  `json:"rejected"`
	Complete  bool `json:"complete"`
}

type RecoverySubject struct {
	Scope           Scope  `json:"scope"`
	ParentID        string `json:"parentId"`
	RunID           string `json:"runId"`
	RunEpoch        string `json:"runEpoch"`
	SubjectRevision string `json:"subjectRevision"`
}

type RecoveryCommandRef struct {
	CommandNamespace string `json:"commandNamespace"`
	CommandID        string `json:"commandId"`
}

type RecoveryObservation struct {
	RecordID         string `json:"recordId"`
	Kind             string `json:"kind"`
	ExecutionID      string `json:"executionId"`
	SourceRunID      string `json:"sourceRunId,omitempty"`
	Observation      string `json:"observation"`
	Decision         string `json:"decision"`
	Reason           string `json:"reason"`
	InspectorVersion int    `json:"inspectorVersion"`
	EvidenceDigest   string `json:"evidenceDigest"`
	CreatedAt        string `json:"createdAt"`
	InspectionID     string `json:"inspectionId,omitempty"`
	Disposition      string `json:"disposition,omitempty"`
}

type RecoveryCurrentEffect struct {
	ExecutionID        string  `json:"executionId"`
	LatestInspectionID *string `json:"latestInspectionId"`
	LatestReviewID     *string `json:"latestReviewId"`
	LatestDisposition  string  `json:"latestDisposition,omitempty"`
	ReviewSatisfied    bool    `json:"reviewSatisfied"`
}

type RecoveryGrantFact struct {
	Authorization RecoveryCommandRef `json:"authorization"`
	State         string             `json:"state"`
}

type RecoveryResultFact struct {
	Action          string `json:"action"`
	ResultSessionID string `json:"resultSessionId"`
	ResultRunID     string `json:"resultRunId,omitempty"`
	ResultEpoch     string `json:"resultEpoch,omitempty"`
	FaultDebit      bool   `json:"faultDebit"`
	Stage           string `json:"stage"`
}

type RecoveryChildPlanRequest struct {
	Scope  Scope  `json:"scope"`
	Cursor string `json:"cursor,omitempty"`
}

type RecoveryChildPlanResult struct {
	Entries []RecoveryPlanEntry `json:"entries"`
	Next    string              `json:"next,omitempty"`
}

type RecoveryPlanEntry struct {
	ChildID                  string           `json:"childId"`
	Kind                     string           `json:"kind,omitempty"`
	Status                   string           `json:"status,omitempty"`
	Subject                  *RecoverySubject `json:"subject,omitempty"`
	Reason                   string           `json:"reason"`
	FaultRecoveriesRemaining *int             `json:"faultRecoveriesRemaining,omitempty"`
	Withdrawn                bool             `json:"withdrawn,omitempty"`
	// WorktreeDigest (1.8) is the last checkout state Core recorded for the subject's run. It is absent
	// when the child has no worktree or no sample of that run. It is not a confirmWorktreeDigest: only
	// the currentDigest of a worktree_confirmation_required refusal is.
	WorktreeDigest string `json:"worktreeDigest,omitempty"`
}

type RecoveryChildEffectsRequest struct {
	Scope           Scope  `json:"scope"`
	ParentID        string `json:"parentId"`
	RunID           string `json:"runId"`
	RunEpoch        string `json:"runEpoch"`
	SubjectRevision string `json:"subjectRevision"`
	Cursor          string `json:"cursor,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

type RecoveryChildEffectsResult struct {
	Effects []RecoveryEffect `json:"effects"`
	Next    string           `json:"next,omitempty"`
}

type RecoveryEffect struct {
	ExecutionID string                `json:"executionId"`
	SourceRunID string                `json:"sourceRunId,omitempty"`
	Tool        string                `json:"tool"`
	ArgsDigest  string                `json:"argsDigest"`
	HasPreState bool                  `json:"hasPreState"`
	Current     RecoveryCurrentEffect `json:"current"`
}

type RecoveryChildInspectionsRequest struct {
	Scope           Scope  `json:"scope"`
	ParentID        string `json:"parentId"`
	RunID           string `json:"runId"`
	RunEpoch        string `json:"runEpoch"`
	SubjectRevision string `json:"subjectRevision"`
	Cursor          string `json:"cursor,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

type RecoveryChildInspectionsResult struct {
	Records []RecoveryObservation `json:"records"`
	Next    string                `json:"next,omitempty"`
}

type RecoveryChildInspectionRequest struct {
	Scope           Scope  `json:"scope"`
	ParentID        string `json:"parentId"`
	RunID           string `json:"runId"`
	RunEpoch        string `json:"runEpoch"`
	SubjectRevision string `json:"subjectRevision"`
	RecordID        string `json:"recordId"`
}

type RecoveryChildInspectionResult struct {
	Record  RecoveryObservation   `json:"record"`
	Current RecoveryCurrentEffect `json:"current"`
}

type RecoveryChildReadObservationRequest struct {
	Scope           Scope  `json:"scope"`
	ParentID        string `json:"parentId"`
	RunID           string `json:"runId"`
	RunEpoch        string `json:"runEpoch"`
	SubjectRevision string `json:"subjectRevision"`
	RequestID       string `json:"requestId"`
	ToolCallID      string `json:"toolCallId"`
}

type RecoveryChildReadObservationResult struct {
	RequestID      string `json:"requestId"`
	ToolCallDigest string `json:"toolCallDigest"`
	Observation    string `json:"observation"`
	Reason         string `json:"reason"`
}

type RecoveryChildDecisionRequest struct {
	Scope    Scope              `json:"scope"`
	ParentID string             `json:"parentId"`
	Command  RecoveryCommandRef `json:"command"`
}

type RecoveryChildDecisionResult struct {
	State      string               `json:"state"`
	Inspection *RecoveryObservation `json:"inspection,omitempty"`
	Grant      *RecoveryGrantFact   `json:"grant,omitempty"`
	Recovery   *RecoveryResultFact  `json:"recovery,omitempty"`
}

type RecoveryChildInspectRequest struct {
	Scope           Scope  `json:"scope"`
	ParentID        string `json:"parentId"`
	RunID           string `json:"runId"`
	RunEpoch        string `json:"runEpoch"`
	SubjectRevision string `json:"subjectRevision"`
	ExecutionID     string `json:"executionId"`
}

type RecoveryChildInspectResult struct {
	Stored      bool                 `json:"stored"`
	Record      *RecoveryObservation `json:"record,omitempty"`
	Observation string               `json:"observation,omitempty"`
	Decision    string               `json:"decision,omitempty"`
	Reason      string               `json:"reason,omitempty"`
}

type RecoveryChildReviewRequest struct {
	Scope                  Scope   `json:"scope"`
	ParentID               string  `json:"parentId"`
	RunID                  string  `json:"runId"`
	RunEpoch               string  `json:"runEpoch"`
	SubjectRevision        string  `json:"subjectRevision"`
	ExecutionID            string  `json:"executionId"`
	InspectionID           string  `json:"inspectionId"`
	ExpectedEvidenceDigest string  `json:"expectedEvidenceDigest"`
	ExpectedReviewID       *string `json:"expectedReviewId"`
	Disposition            string  `json:"disposition"`
}

type RecoveryChildReviewResult struct {
	Record RecoveryObservation `json:"record"`
}

type RecoveryChildReconcileRequest struct {
	Scope           Scope  `json:"scope"`
	ParentID        string `json:"parentId"`
	RunID           string `json:"runId"`
	RunEpoch        string `json:"runEpoch"`
	SubjectRevision string `json:"subjectRevision"`
}

type RecoveryChildReconcileResult struct {
	SessionID         string `json:"sessionId"`
	RunID             string `json:"runId"`
	RunEpoch          string `json:"runEpoch"`
	Status            string `json:"status"`
	Decision          string `json:"decision"`
	AppendedToolRows  *int   `json:"appendedToolRows,omitempty"`
	UnknownRequests   *int   `json:"unknownRequests,omitempty"`
	UnknownExecutions *int   `json:"unknownExecutions,omitempty"`
}

type RecoveryChildAuthorizeRequest struct {
	Scope                 Scope  `json:"scope"`
	ParentID              string `json:"parentId"`
	RunID                 string `json:"runId"`
	RunEpoch              string `json:"runEpoch"`
	SubjectRevision       string `json:"subjectRevision"`
	Action                string `json:"action"`
	ConfirmWorktreeDigest string `json:"confirmWorktreeDigest,omitempty"`
}

type RecoveryChildAuthorizeResult struct {
	Authorization RecoveryCommandRef `json:"authorization"`
	Decision      string             `json:"decision"`
	Action        string             `json:"action"`
}

type RecoveryChildRecoverRequest struct {
	Scope                 Scope               `json:"scope"`
	ParentID              string              `json:"parentId"`
	RunID                 string              `json:"runId"`
	RunEpoch              string              `json:"runEpoch"`
	SubjectRevision       string              `json:"subjectRevision"`
	Action                string              `json:"action"`
	Authorization         *RecoveryCommandRef `json:"authorization,omitempty"`
	ConfirmWorktreeDigest string              `json:"confirmWorktreeDigest,omitempty"`
}

type RecoveryChildRecoverResult struct {
	Result RecoveryResultFact `json:"result"`
}

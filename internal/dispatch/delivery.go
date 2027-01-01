package dispatch

// Merge is a publication, not a second execution grant. Only its body-free
// fields can enter a command receipt. Job is resolved from Home on a claim.
type Merge struct {
	VerificationPolicy                                                               string `json:"-"`
	ID, OperationID, GoalID, EpisodeID, DispatchID, BindingID                        string
	TargetRef, SourceCommit, SourceTree, ExpectedOldOID, CandidateOID, CandidateTree string
	State, Reason, Owner, EvidenceDigest                                             string
	Fence, LeaseMS, CreatedMS, DeadlineMS, Revision, VerifyMS, RemainingMS           int64
	Certificate, AcceptanceCertificate                                               *VerificationCertificate `json:",omitempty"`
	Job                                                                              Job                      `json:"-"`
}

// MergeCommand carries the authenticated Home identity separately from the
// decision. Resolution is supplied by the Target observer, never by a client.
type MergeCommand struct {
	OperationID, Actor, Action, IntentDigest, BotID, GoalID, DispatchID, MergeID                     string
	SourceCommit, TargetRef, ExpectedOldOID, ActualOID, EvidenceDigest, Resolution, ResolutionReason string
	AuthorityRevision, ExpectedRevision, ExpectedFence, VerifyMS, ExpiryMS                           int64
}

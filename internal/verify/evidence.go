package verify

// ReviewScope describes coverage of the proposed answer, in original UTF-8
// bytes. Missing intervals are half-open. The reviewer cannot choose its scope.
type ReviewScope struct {
	Coverage  string      `json:"coverage,omitempty"`
	Uncovered []ByteRange `json:"uncovered,omitempty"`
}

type ByteRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

const (
	CoverageFull    = "full"
	CoverageChunked = "chunked_full"
	CoveragePartial = "partial_truncated"
)

func (s ReviewScope) Complete() bool {
	return (s.Coverage == CoverageFull || s.Coverage == CoverageChunked) && len(s.Uncovered) == 0
}

// RunEvidence contains only observations attributed to the current owner. It
// lives until review; it is not a transcript, Task State or an outcome record.
type RunEvidence struct {
	Executions  []ExecutionFact `json:"executions,omitempty"`
	Artifacts   []ArtifactFact  `json:"artifacts,omitempty"`
	Constraints []Constraint    `json:"constraints,omitempty"`
	Partial     bool            `json:"partial,omitempty"`
	Gaps        []Gap           `json:"gaps,omitempty"`
}

type ExecutionFact struct {
	ID       string `json:"id"`
	Tool     string `json:"tool"`
	Outcome  string `json:"outcome"`
	Coverage string `json:"coverage"`
}

type ArtifactFact struct {
	ID          string `json:"id"`
	ExecutionID string `json:"executionId"`
	Path        string `json:"path"`
	Change      string `json:"change"`
	Exists      bool   `json:"exists"`
	Structure   string `json:"structure"`
	Verified    bool   `json:"verified"`
	Diff        string `json:"diff,omitempty"`
}

type Constraint struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Gap identifiers and links survive settlement, not arbitrary model prose,
// source text, diagnostics, workspace contents or the review payload.
type Gap struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref,omitempty"`
}

type Link struct {
	ClaimID  string   `json:"claimId"`
	Evidence []string `json:"evidence"`
}

type Report struct {
	Scope       ReviewScope      `json:"scope"`
	Passed      bool             `json:"passed"`
	Levels      map[Level]Status `json:"levels,omitempty"`
	Gaps        []Gap            `json:"gaps,omitempty"`
	Links       []Link           `json:"links,omitempty"`
	EvidenceIDs []string         `json:"evidenceIds,omitempty"`
}
